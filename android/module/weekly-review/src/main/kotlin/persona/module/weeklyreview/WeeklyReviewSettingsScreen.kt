package persona.module.weeklyreview

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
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
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.launch
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JDialog
import persona.core.designsystem.JGroup
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRadio
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTimePickerDialog
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.failureReasonText
import persona.core.designsystem.icons.PersonaIcons
import java.time.ZoneId
import java.util.Locale

/**
 * Settings › Weekly Review (`docs/assistant/weekly-review.md` "Settings"):
 * weekly schedule, meeting notification mode, data source switches, Review My Week trigger, and retained history list.
 */
@Composable
fun WeeklyReviewSettingsScreen(
    api: WeeklyReviewApi,
    active: Boolean,
    onBack: () -> Unit,
    onOpenReview: (String) -> Unit,
    modifier: Modifier = Modifier,
    manager: String? = null,
    locale: Locale = Locale.getDefault(),
    zone: ZoneId = ZoneId.systemDefault(),
) {
    val context = LocalContext.current
    val model = remember(api, manager, context) {
        WeeklyReviewSettingsModel(
            api = api,
            manager = manager,
            errorMessage = { failureReasonText(it).resolve(context) },
        )
    }
    LaunchedEffect(model, active) {
        model.load(active)
    }
    val state by model.state.collectAsStateWithLifecycle()
    val scope = rememberCoroutineScope()
    WeeklyReviewSettingsContent(
        state = state,
        active = active,
        onBack = onBack,
        onRetry = { scope.launch { model.load(active) } },
        onSave = { next -> scope.launch { model.save(next) } },
        onStartReview = {
            scope.launch {
                val id = model.startReview()
                if (id != null) onOpenReview(id)
            }
        },
        onOpenReview = onOpenReview,
        modifier = modifier,
        locale = locale,
        zone = zone,
    )
}

@Composable
internal fun WeeklyReviewSettingsContent(
    state: WeeklyReviewSettingsState,
    active: Boolean,
    onBack: () -> Unit,
    onRetry: () -> Unit,
    onSave: (WeeklyReviewSettings) -> Unit,
    onStartReview: () -> Unit,
    onOpenReview: (String) -> Unit,
    modifier: Modifier = Modifier,
    locale: Locale = Locale.getDefault(),
    zone: ZoneId = ZoneId.systemDefault(),
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    var pickingWeekday by remember { mutableStateOf(false) }
    var pickingTime by remember { mutableStateOf(false) }
    var pickingCallMode by remember { mutableStateOf(false) }

    JListPage(
        title = stringResource(R.string.weekly_review_title),
        onBack = onBack,
        largeTitle = false,
        modifier = modifier.testTag("weekly-review-settings"),
    ) {
        if (active) {
            item("intro") {
                Text(
                    text = stringResource(R.string.weekly_review_settings_intro),
                    style = type.callout,
                    color = palette.ink2,
                    modifier = Modifier.padding(top = Tokens.Space.s, bottom = Tokens.Space.xs),
                )
            }
        }
        if (state.saveError != null) {
            item("save-error") {
                JNotice(
                    text = stringResource(R.string.weekly_review_save_failed, state.saveError),
                    status = Status.Error,
                    icon = PersonaIcons.error,
                    modifier = Modifier.padding(top = Tokens.Space.s),
                )
            }
        }
        if (state.loadError != null) {
            item("load-error") {
                JNotice(
                    text = stringResource(R.string.weekly_review_load_failed, state.loadError),
                    status = Status.Error,
                    icon = PersonaIcons.error,
                    actionLabel = stringResource(R.string.weekly_review_retry),
                    onAction = onRetry,
                    modifier = Modifier.padding(top = Tokens.Space.m),
                )
            }
        }
        if (state.loading && state.reviews == null && state.settings == null) {
            item("loading") {
                JLoading()
            }
        } else if (state.settings != null || state.reviews != null) {
            val settings = state.settings
            if (active && settings != null) {
                item("schedule") {
                    WeeklyReviewScheduleSection(
                        settings = settings,
                        saving = state.saving,
                        locale = locale,
                        onToggleEnabled = { on -> onSave(settings.copy(enabled = on)) },
                        onPickWeekday = { pickingWeekday = true },
                        onPickTime = { pickingTime = true },
                    )
                }
                val callMode = settings.callMode
                if (callMode == WeeklyReviewCallMode.Ring || callMode == WeeklyReviewCallMode.Notify) {
                    item("call-mode") {
                        WeeklyReviewCallSection(
                            mode = callMode,
                            saving = state.saving,
                            onPickMode = { pickingCallMode = true },
                        )
                    }
                }
                item("sources") {
                    WeeklyReviewSourcesSection(
                        settings = settings,
                        saving = state.saving,
                        onSave = onSave,
                    )
                }
            }
            if (state.reviews != null || active) {
                item("past-reviews") {
                    WeeklyReviewHistorySection(
                        reviews = state.reviews.orEmpty(),
                        canStart = active,
                        starting = state.starting,
                        startError = state.startError,
                        locale = locale,
                        zone = zone,
                        onStartReview = onStartReview,
                        onOpenReview = onOpenReview,
                    )
                }
            }
        }
    }

    val currentSettings = state.settings
    if (pickingWeekday && currentSettings != null) {
        WeekdayPickerDialog(
            selected = currentSettings.weekday,
            locale = locale,
            onSelect = { day ->
                pickingWeekday = false
                onSave(currentSettings.copy(weekday = day))
            },
            onDismiss = { pickingWeekday = false },
        )
    }
    if (pickingTime && currentSettings != null) {
        JTimePickerDialog(
            initial = WeeklyReviewText.parseClock(currentSettings.time),
            title = stringResource(R.string.weekly_review_time),
            onPick = { picked -> onSave(currentSettings.copy(time = WeeklyReviewText.formatClock(picked))) },
            onDismiss = { pickingTime = false },
        )
    }
    if (pickingCallMode && currentSettings != null) {
        val currentMode = currentSettings.callMode
        if (currentMode == WeeklyReviewCallMode.Ring || currentMode == WeeklyReviewCallMode.Notify) {
            CallModePickerDialog(
                selected = currentMode,
                onSelect = { mode ->
                    pickingCallMode = false
                    onSave(currentSettings.withCallMode(mode))
                },
                onDismiss = { pickingCallMode = false },
            )
        }
    }
}

@Composable
private fun WeeklyReviewScheduleSection(
    settings: WeeklyReviewSettings,
    saving: Boolean,
    locale: Locale,
    onToggleEnabled: (Boolean) -> Unit,
    onPickWeekday: () -> Unit,
    onPickTime: () -> Unit,
) {
    Column {
        JSectionHeader(stringResource(R.string.weekly_review_settings_group))
        JGroup(
            rows = listOf(
                {
                    JSwitchRow(
                        title = stringResource(R.string.weekly_review_enabled),
                        checked = settings.enabled,
                        onCheckedChange = onToggleEnabled,
                        leadingIcon = PersonaIcons.schedule,
                        enabled = !saving,
                        modifier = Modifier.testTag("weekly-review-enabled"),
                    )
                },
                {
                    JRow(
                        title = stringResource(R.string.weekly_review_weekday),
                        value = WeeklyReviewText.weekdayName(settings.weekday, locale),
                        leadingIcon = PersonaIcons.calendarView,
                        onClick = onPickWeekday,
                        enabled = settings.enabled && !saving,
                        modifier = Modifier.testTag("weekly-review-weekday"),
                    )
                },
                {
                    JRow(
                        title = stringResource(R.string.weekly_review_time),
                        value = settings.time,
                        leadingIcon = PersonaIcons.time,
                        onClick = onPickTime,
                        enabled = settings.enabled && !saving,
                        modifier = Modifier.testTag("weekly-review-time"),
                    )
                },
            ),
        )
        SectionFooterText(stringResource(R.string.weekly_review_enabled_hint))
    }
}

@Composable
private fun WeeklyReviewCallSection(
    mode: WeeklyReviewCallMode,
    saving: Boolean,
    onPickMode: () -> Unit,
) {
    Column {
        JSectionHeader(stringResource(R.string.weekly_review_call_group))
        JGroup(
            rows = listOf {
                JRow(
                    title = stringResource(R.string.weekly_review_call_label),
                    subtitle = callModeLabel(mode),
                    leadingIcon = PersonaIcons.voiceChannel,
                    onClick = onPickMode,
                    enabled = !saving,
                    modifier = Modifier.testTag("weekly-review-call-mode"),
                )
            },
        )
        SectionFooterText(stringResource(R.string.weekly_review_call_hint))
    }
}

@Composable
private fun WeeklyReviewSourcesSection(
    settings: WeeklyReviewSettings,
    saving: Boolean,
    onSave: (WeeklyReviewSettings) -> Unit,
) {
    val sources = settings.sources
    Column {
        JSectionHeader(stringResource(R.string.weekly_review_sources_group))
        JGroup(
            rows = listOf(
                {
                    JSwitchRow(
                        title = stringResource(R.string.weekly_review_source_todos),
                        subtitle = stringResource(R.string.weekly_review_source_todos_hint),
                        checked = sources.todos,
                        onCheckedChange = { onSave(settings.copy(sources = sources.copy(todos = it))) },
                        leadingIcon = PersonaIcons.todo,
                        enabled = !saving,
                        modifier = Modifier.testTag("weekly-review-source-todos"),
                    )
                },
                {
                    JSwitchRow(
                        title = stringResource(R.string.weekly_review_source_assistant),
                        subtitle = stringResource(R.string.weekly_review_source_assistant_hint),
                        checked = sources.assistant,
                        onCheckedChange = { onSave(settings.copy(sources = sources.copy(assistant = it))) },
                        leadingIcon = PersonaIcons.time,
                        enabled = !saving,
                        modifier = Modifier.testTag("weekly-review-source-assistant"),
                    )
                },
                {
                    JSwitchRow(
                        title = stringResource(R.string.weekly_review_source_conversations),
                        subtitle = stringResource(R.string.weekly_review_source_conversations_hint),
                        checked = sources.conversations,
                        onCheckedChange = { onSave(settings.copy(sources = sources.copy(conversations = it))) },
                        leadingIcon = PersonaIcons.conversation,
                        enabled = !saving,
                        modifier = Modifier.testTag("weekly-review-source-conversations"),
                    )
                },
                {
                    JSwitchRow(
                        title = stringResource(R.string.weekly_review_source_agents),
                        subtitle = stringResource(R.string.weekly_review_source_agents_hint),
                        checked = sources.agents,
                        onCheckedChange = { onSave(settings.copy(sources = sources.copy(agents = it))) },
                        leadingIcon = PersonaIcons.agents,
                        enabled = !saving,
                        modifier = Modifier.testTag("weekly-review-source-agents"),
                    )
                },
                {
                    JSwitchRow(
                        title = stringResource(R.string.weekly_review_source_chats),
                        subtitle = stringResource(R.string.weekly_review_source_chats_hint),
                        checked = sources.chats,
                        onCheckedChange = { onSave(settings.copy(sources = sources.copy(chats = it))) },
                        leadingIcon = PersonaIcons.messagesApp,
                        enabled = !saving,
                        modifier = Modifier.testTag("weekly-review-source-chats"),
                    )
                },
                {
                    JSwitchRow(
                        title = stringResource(R.string.weekly_review_source_knowledge),
                        subtitle = stringResource(R.string.weekly_review_source_knowledge_hint),
                        checked = sources.knowledge,
                        onCheckedChange = { onSave(settings.copy(sources = sources.copy(knowledge = it))) },
                        leadingIcon = PersonaIcons.knowledge,
                        enabled = !saving,
                        modifier = Modifier.testTag("weekly-review-source-knowledge"),
                    )
                },
            ),
        )
        SectionFooterText(stringResource(R.string.weekly_review_sources_hint))
    }
}

@Composable
private fun WeeklyReviewHistorySection(
    reviews: List<WeeklyReviewSummary>,
    canStart: Boolean,
    starting: Boolean,
    startError: String?,
    locale: Locale,
    zone: ZoneId,
    onStartReview: () -> Unit,
    onOpenReview: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        JSectionHeader(stringResource(R.string.weekly_review_past_group))
        if (canStart) {
            JButton(
                text = stringResource(R.string.weekly_review_review_now),
                onClick = onStartReview,
                icon = PersonaIcons.run,
                kind = JButtonKind.Primary,
                loading = starting,
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("weekly-review-start"),
            )
            if (!startError.isNullOrBlank()) {
                JNotice(
                    text = stringResource(R.string.weekly_review_start_failed, startError),
                    status = Status.Error,
                    icon = PersonaIcons.error,
                    modifier = Modifier.testTag("weekly-review-start-error"),
                )
            }
        }
        if (reviews.isEmpty()) {
            Text(
                text = stringResource(R.string.weekly_review_none_yet),
                style = type.callout,
                color = palette.ink3,
                modifier = Modifier.padding(vertical = Tokens.Space.s),
            )
        } else {
            JGroup(
                rows = reviews.map { review ->
                    {
                        val windowText = WeeklyReviewText.windowDates(review.from, review.to, locale, zone)
                            ?.let { (fromText, toText) ->
                                stringResource(R.string.weekly_review_window, fromText, toText)
                            }
                        val statusBadge = when (review.state) {
                            WeeklyReviewState.Preparing -> stringResource(R.string.weekly_review_state_preparing)
                            WeeklyReviewState.Failed -> stringResource(R.string.weekly_review_state_failed)
                            else -> null
                        }
                        JRow(
                            title = review.title,
                            subtitle = windowText,
                            value = statusBadge,
                            onClick = { onOpenReview(review.id) },
                            chevron = true,
                            modifier = Modifier.testTag("weekly-review-row-${review.id}"),
                        )
                    }
                },
            )
        }
    }
}

@Composable
private fun WeekdayPickerDialog(
    selected: Int,
    locale: Locale,
    onSelect: (Int) -> Unit,
    onDismiss: () -> Unit,
) {
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.weekly_review_weekday),
    ) {
        Column {
            (1..7).forEach { day ->
                JRow(
                    title = WeeklyReviewText.weekdayName(day, locale),
                    trailing = { JRadio(selected = day == selected, onClick = null) },
                    onClick = { onSelect(day) },
                    chevron = false,
                )
            }
        }
    }
}

@Composable
private fun CallModePickerDialog(
    selected: WeeklyReviewCallMode,
    onSelect: (WeeklyReviewCallMode) -> Unit,
    onDismiss: () -> Unit,
) {
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.weekly_review_call_label),
    ) {
        Column {
            listOf(WeeklyReviewCallMode.Ring, WeeklyReviewCallMode.Notify).forEach { mode ->
                JRow(
                    title = callModeLabel(mode),
                    trailing = { JRadio(selected = mode == selected, onClick = null) },
                    onClick = { onSelect(mode) },
                    chevron = false,
                )
            }
        }
    }
}

@Composable
private fun callModeLabel(mode: WeeklyReviewCallMode): String = when (mode) {
    WeeklyReviewCallMode.Ring -> stringResource(R.string.weekly_review_call_ring)
    WeeklyReviewCallMode.Notify -> stringResource(R.string.weekly_review_call_notify)
    WeeklyReviewCallMode.Unknown -> ""
}

@Composable
private fun SectionFooterText(text: String) {
    Text(
        text = text,
        style = PersonaTheme.type.caption,
        color = PersonaTheme.palette.ink3,
        modifier = Modifier.padding(top = Tokens.Space.xs, start = Tokens.Space.xs, end = Tokens.Space.xs),
    )
}
