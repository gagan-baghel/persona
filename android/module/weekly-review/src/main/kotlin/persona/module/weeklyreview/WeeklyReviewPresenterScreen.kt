package persona.module.weeklyreview

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.launch
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JLoading
import persona.core.designsystem.JPage
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.failureReasonText
import persona.core.designsystem.icons.PersonaIcons
import java.time.ZoneId
import java.util.Locale

/**
 * Full-screen weekly review presenter (`docs/design/DESIGN_SYSTEM.md` "Presenting a weekly review", #19128):
 * one page per screen via [HorizontalPager], page indicator bar, meeting slot bar, and preparing/failed/error states.
 */
@Composable
fun WeeklyReviewPresenterScreen(
    reviewId: String,
    api: WeeklyReviewApi,
    active: Boolean,
    onClose: () -> Unit,
    modifier: Modifier = Modifier,
    manager: String? = null,
    onOpenReview: ((String) -> Unit)? = null,
    initialPage: Int = 0,
    locale: Locale = Locale.getDefault(),
    zone: ZoneId = ZoneId.systemDefault(),
) {
    val context = LocalContext.current
    val model = remember(api, manager, context) {
        WeeklyReviewPresenterModel(
            api = api,
            manager = manager,
            errorMessage = { failureReasonText(it).resolve(context) },
        )
    }
    var reloadRound by remember(reviewId) { mutableIntStateOf(0) }
    LaunchedEffect(model, reviewId, active, reloadRound) {
        model.follow(reviewId, pollPreparing = active)
    }
    val state by model.state.collectAsStateWithLifecycle()
    val isCalling = state.review?.id == reviewId &&
        (state.review?.meeting?.call == WeeklyReviewMeetingCall.Ringing ||
            state.review?.meeting?.call == WeeklyReviewMeetingCall.Answered)
    LaunchedEffect(model, reviewId, active, isCalling) {
        if (active && isCalling) model.pollCall(reviewId)
    }
    val scope = rememberCoroutineScope()
    WeeklyReviewPresenterContent(
        state = state,
        active = active,
        onClose = onClose,
        onRetry = { reloadRound++ },
        onTryAgain = {
            scope.launch {
                val started = model.tryAgain()
                if (started != null) {
                    if (started.id == reviewId) reloadRound++ else onOpenReview?.invoke(started.id)
                }
            }
        },
        onPickMeeting = { pick, key -> scope.launch { model.pickMeeting(pick, key) } },
        onChangingSlot = model::setChangingSlot,
        modifier = modifier,
        initialPage = initialPage,
        locale = locale,
        zone = zone,
    )
}

@Composable
internal fun WeeklyReviewPresenterContent(
    state: WeeklyReviewPresenterState,
    active: Boolean,
    onClose: () -> Unit,
    onRetry: () -> Unit,
    onTryAgain: () -> Unit,
    onPickMeeting: (WeeklyReviewMeetingPick, String) -> Unit,
    onChangingSlot: (Boolean) -> Unit,
    modifier: Modifier = Modifier,
    initialPage: Int = 0,
    locale: Locale = Locale.getDefault(),
    zone: ZoneId = ZoneId.systemDefault(),
) {
    val review = state.review
    val ready = review != null && review.state == WeeklyReviewState.Ready
    val pages = if (ready) review.pages else emptyList()
    val clampedInitial = if (pages.isEmpty()) 0 else initialPage.coerceIn(0, pages.lastIndex)
    val pagerState = key(review?.id) {
        rememberPagerState(initialPage = clampedInitial, pageCount = { pages.size.coerceAtLeast(1) })
    }
    val currentPage = pagerState.currentPage.coerceIn(0, (pages.size - 1).coerceAtLeast(0))
    val scope = rememberCoroutineScope()

    val title = review?.title?.takeIf { it.isNotBlank() } ?: stringResource(R.string.weekly_review_title)
    val window = review?.let { r ->
        WeeklyReviewText.windowDates(r.from, r.to, locale, zone)?.let { (fromText, toText) ->
            stringResource(R.string.weekly_review_window, fromText, toText)
        }
    }
    val subtitle = when {
        ready && pages.isNotEmpty() && !window.isNullOrBlank() ->
            stringResource(R.string.weekly_review_window_and_page, window, currentPage + 1, pages.size)
        ready && pages.isNotEmpty() ->
            stringResource(R.string.weekly_review_page_of, currentPage + 1, pages.size)
        else -> window
    }

    JPage(
        title = title,
        subtitle = subtitle,
        onBack = onClose,
        modifier = modifier.testTag("weekly-review-presenter"),
        bottomBar = if (ready && pages.size > 1) {
            {
                WeeklyReviewPageBar(
                    current = currentPage,
                    pages = pages,
                    onSelect = { target -> scope.launch { pagerState.animateScrollToPage(target) } },
                )
            }
        } else {
            null
        },
    ) { padding ->
        if (!ready) {
            WeeklyReviewStatusBody(
                state = state,
                active = active,
                padding = padding,
                onRetry = onRetry,
                onTryAgain = onTryAgain,
            )
        } else {
            Column(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(padding),
            ) {
                if (pages.isEmpty()) {
                    Box(
                        modifier = Modifier
                            .weight(1f)
                            .fillMaxWidth()
                            .padding(Tokens.Space.xl),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            text = stringResource(R.string.weekly_review_no_pages),
                            style = PersonaTheme.type.callout,
                            color = PersonaTheme.palette.ink2,
                            textAlign = TextAlign.Center,
                        )
                    }
                } else {
                    HorizontalPager(
                        state = pagerState,
                        modifier = Modifier
                            .weight(1f)
                            .fillMaxWidth()
                            .testTag("weekly-review-pager"),
                    ) { pageIndex ->
                        val page = pages.getOrNull(pageIndex) ?: return@HorizontalPager
                        Box(
                            modifier = Modifier
                                .fillMaxSize()
                                .verticalScroll(rememberScrollState())
                                .padding(horizontal = Tokens.Space.xl, vertical = Tokens.Space.l),
                            contentAlignment = Alignment.Center,
                        ) {
                            WeeklyReviewSlide(
                                page = page,
                                modifier = Modifier.widthIn(max = Tokens.Size.readable),
                                locale = locale,
                                zone = zone,
                            )
                        }
                    }
                }
                val meeting = review.meeting
                if (active && meeting != null && meeting.state != WeeklyReviewMeetingState.Unknown) {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s),
                        contentAlignment = Alignment.Center,
                    ) {
                        WeeklyReviewMeetingBar(
                            meeting = meeting,
                            pickingKey = state.pickingKey,
                            pickError = state.pickError,
                            changing = state.changingSlot,
                            onChanging = onChangingSlot,
                            onPick = onPickMeeting,
                            modifier = Modifier.widthIn(max = Tokens.Size.readable),
                            locale = locale,
                            zone = zone,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun WeeklyReviewStatusBody(
    state: WeeklyReviewPresenterState,
    active: Boolean,
    padding: PaddingValues,
    onRetry: () -> Unit,
    onTryAgain: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val review = state.review
    Box(
        modifier = Modifier
            .fillMaxSize()
            .padding(padding)
            .padding(Tokens.Space.xl),
        contentAlignment = Alignment.Center,
    ) {
        Column(
            modifier = Modifier.widthIn(max = Tokens.Size.readable),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            when {
                state.loadError != null -> {
                    Text(
                        text = stringResource(R.string.weekly_review_load_failed, state.loadError),
                        style = type.callout,
                        color = palette.ink2,
                        textAlign = TextAlign.Center,
                    )
                    JButton(
                        text = stringResource(R.string.weekly_review_retry),
                        onClick = onRetry,
                        icon = PersonaIcons.retry,
                        kind = JButtonKind.Primary,
                        modifier = Modifier.testTag("weekly-review-retry"),
                    )
                }
                review == null && state.loading -> {
                    JLoading()
                }
                review?.state == WeeklyReviewState.Failed -> {
                    Text(
                        text = review.problem?.takeIf { it.isNotBlank() }
                            ?: stringResource(R.string.weekly_review_failed),
                        style = type.callout,
                        color = palette.ink2,
                        textAlign = TextAlign.Center,
                    )
                    if (active) {
                        JButton(
                            text = stringResource(R.string.weekly_review_try_again),
                            onClick = onTryAgain,
                            icon = PersonaIcons.retry,
                            kind = JButtonKind.Primary,
                            loading = state.startingAgain,
                            modifier = Modifier.testTag("weekly-review-try-again"),
                        )
                        if (!state.startError.isNullOrBlank()) {
                            Text(
                                text = stringResource(R.string.weekly_review_start_failed, state.startError),
                                style = type.caption,
                                color = palette.danger.text,
                                textAlign = TextAlign.Center,
                                modifier = Modifier.testTag("weekly-review-start-error"),
                            )
                        }
                    }
                }
                !active -> {
                    Text(
                        text = stringResource(R.string.weekly_review_state_preparing),
                        style = type.callout,
                        color = palette.ink3,
                        textAlign = TextAlign.Center,
                    )
                }
                else -> {
                    JLoading(text = stringResource(R.string.weekly_review_preparing))
                    Text(
                        text = stringResource(R.string.weekly_review_preparing_hint),
                        style = type.caption,
                        color = palette.ink3,
                        textAlign = TextAlign.Center,
                        modifier = Modifier.testTag("weekly-review-preparing"),
                    )
                }
            }
        }
    }
}

@Composable
private fun WeeklyReviewPageBar(
    current: Int,
    pages: List<WeeklyReviewPage>,
    onSelect: (Int) -> Unit,
) {
    val palette = PersonaTheme.palette
    val pagesLabel = stringResource(R.string.weekly_review_pages_label)
    val pageOf = stringResource(R.string.weekly_review_page_of, current + 1, pages.size)
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs)
            .semantics { contentDescription = "$pagesLabel: $pageOf" },
        horizontalArrangement = Arrangement.Center,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        JIconButton(
            icon = PersonaIcons.back,
            contentDescription = stringResource(R.string.weekly_review_previous_page),
            onClick = { onSelect((current - 1).coerceAtLeast(0)) },
            enabled = current > 0,
            raised = false,
            modifier = Modifier.testTag("weekly-review-prev"),
        )
        Spacer(Modifier.width(Tokens.Space.m))
        Row(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalAlignment = Alignment.CenterVertically,
            modifier = Modifier.testTag("weekly-review-dots"),
        ) {
            pages.forEachIndexed { index, page ->
                val isCurrent = index == current
                Box(
                    modifier = Modifier
                        .height(Tokens.Space.s)
                        .width(if (isCurrent) Tokens.Space.xl else Tokens.Space.s)
                        .clip(CircleShape)
                        .background(if (isCurrent) palette.accent else palette.line)
                        .clickable(role = Role.Tab) { onSelect(index) }
                        .semantics {
                            selected = isCurrent
                            contentDescription = page.title
                        },
                )
            }
        }
        Spacer(Modifier.width(Tokens.Space.m))
        JIconButton(
            icon = PersonaIcons.forward,
            contentDescription = stringResource(R.string.weekly_review_next_page),
            onClick = { onSelect((current + 1).coerceAtMost(pages.lastIndex)) },
            enabled = current < pages.lastIndex,
            raised = false,
            modifier = Modifier.testTag("weekly-review-next"),
        )
    }
}
