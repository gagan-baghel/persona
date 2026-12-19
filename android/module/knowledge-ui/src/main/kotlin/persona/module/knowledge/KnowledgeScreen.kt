package persona.module.knowledge

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import persona.core.designsystem.*
import persona.core.navigation.KnowledgeDetailRoute
import persona.core.navigation.KnowledgeMapRoute
import persona.core.designsystem.text
import persona.core.domain.sort.workLine
import android.content.Intent
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.Text
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import persona.core.designsystem.icons.PhIcon
import persona.core.designsystem.icons.PhIcons
import persona.core.designsystem.icons.PersonaIcons
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.repeatOnLifecycle
import com.mikepenz.markdown.compose.components.markdownComponents
import com.mikepenz.markdown.compose.elements.MarkdownBulletList
import com.mikepenz.markdown.compose.elements.MarkdownOrderedList
import com.mikepenz.markdown.compose.elements.listDepth
import com.mikepenz.markdown.m3.Markdown
import com.mikepenz.markdown.m3.markdownColor
import com.mikepenz.markdown.m3.markdownTypography
import com.mikepenz.markdown.model.State as MarkdownState
import com.mikepenz.markdown.model.parseMarkdown
import com.mikepenz.markdown.compose.components.CurrentComponentsBridge
import persona.core.contracts.AgentState
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.api.*
import persona.core.contracts.isTraeCliId
import persona.core.navigation.AppTab
import persona.core.navigation.ChatRoute
import persona.core.navigation.ConversationKind
import persona.core.navigation.Navigator
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.module.knowledge.recording.LarkMeetingCallbacks
import persona.module.knowledge.recording.LarkMeetingUiState
import persona.module.knowledge.recording.MeetingRecordingCallbacks
import persona.module.knowledge.recording.MeetingRecordingUiState
import persona.module.knowledge.recording.meetingRecorderSection
import java.net.URI
import java.time.OffsetDateTime
import androidx.annotation.StringRes
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource

/** Timeline lines shown before "Show all" (as iOS and the old app). */
private const val LOG_SHOWN = 6

@Composable
internal fun KnowledgeScreen(
    model: KnowledgeViewModel,
    navigator: Navigator,
    recordingOn: Boolean = true,
    recordingState: MeetingRecordingUiState? = null,
    recordingCallbacks: MeetingRecordingCallbacks? = null,
    larkFeatureOn: Boolean = false,
    larkState: LarkMeetingUiState? = null,
    larkCallbacks: LarkMeetingCallbacks? = null,
) {
    val page by model.page.collectAsStateWithLifecycle()
    val topicsCuration by model.topicsCuration.collectAsStateWithLifecycle()
    // The list is the current assistant's (a model per assistant): an entry opens as its.
    val owner = persona.core.designsystem.currentAssistant().id
    var tagMenu by remember { mutableStateOf(false) }
    var ignored by rememberSaveable(page.scope?.path) { mutableStateOf(false) }
    val search = page.filter.query.isNotBlank()
    val shown = if (search) page.groups.isNotEmpty() else page.entries.isNotEmpty()
    val isMeetingsTab = !search && (page.filter.kind == KnowledgeKind.Meetings || page.filter.kind == KnowledgeKind.Recordings)
    val currentLarkCallbacks by rememberUpdatedState(larkCallbacks)
    LaunchedEffect(isMeetingsTab) {
        currentLarkCallbacks?.onMeetingsTabVisible(isMeetingsTab)
    }
    DisposableEffect(Unit) {
        onDispose { currentLarkCallbacks?.onMeetingsTabVisible(false) }
    }
    val onRefreshAll: () -> Unit = {
        model.refresh()
        if (isMeetingsTab) currentLarkCallbacks?.onRefresh()
    }
    // A regular-width root draws the sidebar button (LocalIsSidebarRoot); elsewhere this Back stays (iOS sidebarRootPage).
    JListPage(stringResource(R.string.knowledge_ui_title), onBack = if (LocalIsSidebarRoot.current) null else navigator::back, largeTitle = true,
        refreshing = page.loading && shown, onRefresh = onRefreshAll,
        actions = {
            JIconButton(PersonaIcons.knowledgeMap, stringResource(R.string.knowledge_ui_map_open), { navigator.navigate(KnowledgeMapRoute(owner)) })
            if (!search) JIconButton(PhIcons.FunnelSimple, page.filter.tag?.let { stringResource(R.string.knowledge_ui_filter_tag_current, it) }
                ?: stringResource(R.string.knowledge_ui_filter_tag), { tagMenu = true },
                badge = page.filter.tag != null)
            JIconButton(PhIcons.ArrowClockwise, stringResource(R.string.knowledge_ui_refresh), onRefreshAll, enabled = !page.loading)
        }) {
        item("search") {
            JSearchField(page.filter.query, model::query, stringResource(R.string.knowledge_ui_search), Modifier.padding(vertical = Tokens.Space.s))
        }
        // Search covers every kind: the chips (one of them lit) would say otherwise.
        if (!search) item("kinds") {
            KindChips(page.filter.kind, page.entries.size.takeIf { page.loaded }, model::kind)
            page.filter.tag?.let { JTag(stringResource(R.string.knowledge_ui_tag_chip, it), Modifier.padding(top = Tokens.Space.s)) }
        }
        // A reload that failed over what is still shown says so above it (the whole-page error is for an empty page, #3991).
        if (page.paired && shown) page.message?.let { message -> item("reload-error") { JNotice(stringResource(message), Modifier.padding(vertical = Tokens.Space.s), status = Status.NeedsYou) } }
        when {
            !page.paired -> item("unpaired") {
                JEmptyState(stringResource(R.string.knowledge_ui_unpaired_title), stringResource(R.string.knowledge_ui_unpaired_text))
            }
            search -> searchResults(page, navigator, owner)
            else -> {
                val effectiveRecordingState = recordingState
                if (effectiveRecordingState != null) {
                    val meetingsTab = page.filter.kind == KnowledgeKind.Meetings || page.filter.kind == KnowledgeKind.Recordings
                    val callbacks = recordingCallbacks ?: MeetingRecordingCallbacks(
                        onOpenMinutes = { id -> navigator.navigate(KnowledgeDetailRoute(KnowledgeKind.Recordings, id, owner)) },
                    )
                    meetingRecorderSection(
                        state = effectiveRecordingState,
                        showIdleEntry = meetingsTab,
                        recordingOn = recordingOn,
                        callbacks = callbacks,
                        larkJoinAvailable = larkFeatureOn && larkState != null && !larkState.hiddenByHub,
                        larkState = larkState,
                        larkCallbacks = larkCallbacks,
                    )
                }
                if (page.filter.kind == KnowledgeKind.Topics) {
                    topicsCurationCard(topicsCuration, model::setTopicsCuration) {
                        navigator.navigate(KnowledgeMapRoute(owner))
                    }
                }
                listContent(page, ignored, { ignored = !ignored }, navigator, model::refresh, owner)
            }
        }
    }
    if (tagMenu) JActionSheet(listOf(JAction(stringResource(R.string.knowledge_ui_all), checked = page.filter.tag == null) { model.tag(null) }) +
        page.tags.map { tag -> JAction("#$tag", checked = page.filter.tag == tag) { model.tag(tag) } },
        { tagMenu = false }, stringResource(R.string.knowledge_ui_filter_tag))
}

/** The six kinds as chips; the chosen one says how many it holds once loaded. */
@Composable
private fun KindChips(kind: KnowledgeKind, count: Int?, onPick: (KnowledgeKind) -> Unit) {
    Row(
        Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(vertical = Tokens.Space.xs),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        KnowledgeKind.entries.filter { it != KnowledgeKind.Recordings }.forEach { option ->
            val on = option == kind
            JChip(option.label(), selected = on, onClick = { onPick(option) }, count = if (on) count else null)
        }
    }
}

private fun LazyListScope.listContent(page: KnowledgePage, showIgnored: Boolean, toggleIgnored: () -> Unit, navigator: Navigator, retry: () -> Unit,
    owner: String) {
    val kind = page.filter.kind
    when {
        page.entries.isEmpty() && page.message != null -> item("error") { KnowledgeFailure(R.string.knowledge_ui_error_title, requireNotNull(page.message), retry) }
        page.entries.isEmpty() && !page.loaded -> item("loading") { JLoading() }
        page.entries.isEmpty() -> item("empty") {
            JEmptyState(page.filter.tag?.let { stringResource(kind.words.emptyTag, it) } ?: stringResource(kind.words.empty),
                stringResource(R.string.knowledge_ui_empty_text), icon = kind.words.icon)
        }
        else -> {
            val sections = if (kind == KnowledgeKind.Projects) projectSections(page.entries) else kindSections(page.entries, page.filter.tag)
            sections.forEach { section ->
                item(key = "section/${section.key}", contentType = "section") {
                    JSectionHeader(section.tag?.let { "#$it" } ?: stringResource(section.title), count = section.entries.size,
                        onClick = if (section.collapsed) toggleIgnored else null, open = showIgnored, trailingIsFoldAction = true,
                        trailing = if (section.collapsed) stringResource(if (showIgnored) R.string.knowledge_ui_collapse else R.string.knowledge_ui_expand) else null)
                }
                if (!section.collapsed || showIgnored) items(section.entries, key = { "entry/${it.key}" }, contentType = { "entry" }) {
                    KnowledgeRow(it, onClick = { navigator.open(it, owner) })
                }
                section.note?.let { note -> item(key = "note/${section.key}", contentType = "note") { Note(stringResource(note)) } }
            }
        }
    }
}

private fun LazyListScope.searchResults(page: KnowledgePage, navigator: Navigator, owner: String) {
    val query = page.filter.query.trim()
    when {
        page.groups.isEmpty() && page.message != null -> item("error") { KnowledgeFailure(R.string.knowledge_ui_search_error, requireNotNull(page.message), null) }
        page.groups.isEmpty() && !page.loaded -> item("searching") { JLoading() }
        page.groups.isEmpty() -> item("nothing") {
            JEmptyState(stringResource(R.string.knowledge_ui_nothing_found), stringResource(R.string.knowledge_ui_nothing_found_text, query), icon = PhIcons.MagnifyingGlass)
        }
        else -> searchSections(page.groups).forEach { (kind, groups) ->
            item(key = "hits/${kind.wire}", contentType = "section") { JSectionHeader(kind.label(), count = groups.size) }
            items(groups, key = { "hit/${it.key}" }, contentType = { "hit" }) { group ->
                KnowledgeRow(group.entry, metadata = group.named, name = if (group.named) group.entry.name else kind.label(), onClick = { navigator.open(group.entry, owner, query = query) }, trailing = {
                    if (group.hits.size > 2) Text(pluralStringResource(R.plurals.knowledge_ui_hits, group.hits.size, group.hits.size), style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3, maxLines = 1)
                }) {
                    group.hits.take(2).forEach { hit ->
                        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                            Text(hit.source.label(), style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            Text(marked(hit.text, query), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2,
                                maxLines = 2, overflow = TextOverflow.Ellipsis)
                        }
                    }
                }
            }
        }
    }
}

/** [text] with every word of [query] set in the page's strong ink. */
@Composable
private fun marked(text: String, query: String): AnnotatedString {
    val strong = SpanStyle(color = PersonaTheme.palette.ink, fontWeight = FontWeight.SemiBold)
    return remember(text, query, strong) {
        val ranges = queryRanges(text, query)
        buildAnnotatedString {
            var at = 0
            ranges.forEach { range ->
                append(text, at, range.first)
                withStyle(strong) { append(text, range.first, range.last + 1) }
                at = range.last + 1
            }
            append(text, at, text.length)
        }
    }
}

@Composable
private fun KnowledgeRow(
    entry: KnowledgeEntry,
    onClick: () -> Unit,
    metadata: Boolean = true,
    name: String = entry.name,
    trailing: @Composable () -> Unit = {},
    extra: @Composable ColumnScope.() -> Unit = {},
) {
    val imported = entry.imported
    val notes = imported?.let { importedNotesTitle(it.source) }
    JCard(Modifier.padding(bottom = Tokens.Space.m).then(
        if (notes == null) Modifier else Modifier.semantics { stateDescription = notes }), onClick = onClick) {
        if (imported == null) {
            // Unmatched rows keep the layout and accessibility they had before #9994.
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                KnowledgeRowContent(entry, metadata, name, trailing, extra)
            }
        } else Row(verticalAlignment = Alignment.Top) {
            KnowledgeImportedAvatar(entry)
            Spacer(Modifier.width(Tokens.Space.m))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                KnowledgeRowContent(entry, metadata, name, trailing, extra)
            }
        }
    }
}

@Composable
private fun ColumnScope.KnowledgeRowContent(
    entry: KnowledgeEntry,
    metadata: Boolean,
    name: String,
    trailing: @Composable () -> Unit,
    extra: @Composable ColumnScope.() -> Unit,
) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        Text(name, style = PersonaTheme.type.title, color = PersonaTheme.palette.ink, maxLines = 2, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f))
        trailing()
    }
    if (metadata) EntryMetadata(entry)
    entry.oneLine?.takeIf { it.isNotBlank() && metadata }?.let {
        Text(it, style = PersonaTheme.type.body, color = PersonaTheme.palette.ink2, maxLines = 3, overflow = TextOverflow.Ellipsis)
    }
    extra()
}

/** Only a recording that stands for an imported meeting gets this new avatar: its connector's brand on the light logo
 * backing, or a gray link for a connector without a brand. The row's state description names the notes for TalkBack. */
@Composable
private fun KnowledgeImportedAvatar(entry: KnowledgeEntry) {
    val imported = entry.imported ?: return
    val brand = connectorBrand(imported.source.orEmpty())
    val palette = PersonaTheme.palette
    Box(Modifier.testTag("knowledge-imported-avatar-${entry.id}")) {
        JAvatar(entry.name, icon = PersonaIcons.recording)
        Box(
            Modifier.align(Alignment.BottomEnd).offset(Tokens.Space.xs, Tokens.Space.xs).size(Tokens.Size.badge)
                .clip(CircleShape).background(if (brand == null) palette.ink3 else palette.catalogLogoBackground)
                .border(Tokens.Size.lineMedium, palette.background, CircleShape).clearAndSetSemantics {},
            contentAlignment = Alignment.Center,
        ) {
            if (brand != null) JBrandMark(brand, Tokens.Size.markS, contentDescription = null)
            else JIcon(PersonaIcons.link, null, size = Tokens.Size.markXS, tint = palette.onMediaBackdrop, decorative = true)
        }
    }
}

@Composable
private fun importedNotesTitle(source: String?): String = stringResource(
    if (connectorBrand(source.orEmpty()) == null) R.string.knowledge_ui_imported_original else R.string.knowledge_ui_imported_lark)

/** Importance in its tone (P0 needs you, P1 is busy), the project's kind and status, relevance, the first tags. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun EntryMetadata(entry: KnowledgeEntry, allTags: Boolean = false) {
    FlowRow(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s - Tokens.Space.xxs), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s - Tokens.Space.xxs)) {
        entry.importance?.takeIf { it.isNotBlank() }?.let { JTag(it, status = importanceStatus(it)) }
        if (entry.isProject) {
            JTag(stringResource(if (entry.projectKind == "long") R.string.knowledge_ui_project_long else R.string.knowledge_ui_project_short))
            entry.projectStatusLabel?.let { JTag(stringResource(it)) }
        }
        if (entry.isRecording) recordingDevice(entry.extra)?.let { JTag(it.label()) }
        if (entry.relevance > 0) JTag(stringResource(R.string.knowledge_ui_relevance, entry.relevance.coerceIn(0, 100)), status = relevanceStatus(entry.relevance))
        entry.tags.orEmpty().let { if (allTags) it else it.take(3) }.forEach { JTag("#$it") }
    }
    val locale = currentLocale
    val updated = remember(entry.updated, locale) {
        runCatching { OffsetDateTime.parse(entry.updated).takeIf { it.year > 1970 }
            ?.let { LocalizedFormats.format(it.toInstant(), LocalizedFormats.DATE_TIME, locale) } }.getOrNull()
    }
    updated?.let { Text(stringResource(if (entry.isRecording) R.string.knowledge_ui_recorded else R.string.knowledge_ui_updated, it), style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3) }
}

/** P0 in the "Needs you" tone, P1 in the "Working" tone (iOS `ImportanceBadge`); P2 and P3 quiet. */
internal fun importanceStatus(importance: String?): Status? = when (importance) {
    "P0" -> Status.NeedsYou
    "P1" -> Status.Working
    else -> null
}

/** Relevance to me: high in the "Needs you" tone, middling in the "Working" tone, low quiet (iOS `RelevanceMeter`). */
private fun relevanceStatus(relevance: Int): Status? = when {
    relevance >= 70 -> Status.NeedsYou
    relevance >= 40 -> Status.Working
    else -> null
}

@Composable
internal fun KnowledgeDetailScreen(
    model: KnowledgeDetailViewModel,
    navigator: Navigator,
    openLinkInApp: (String) -> Unit,
    onNewAgent: ((KnowledgeAgentStart) -> Unit)? = null,
    /** The hub's recording module is on ([knowledgeEntries] reads its flag); off, a recording's page only reads (#15214). */
    recordingOn: Boolean = true,
) {
    val page by model.page.collectAsStateWithLifecycle()
    val sending by model.sending.collectAsStateWithLifecycle()
    val tagging by model.tagging.collectAsStateWithLifecycle()
    val minutesWork by model.minutesWork.collectAsStateWithLifecycle()
    val meetingWork by model.meetingHandoffWork.collectAsStateWithLifecycle()
    val handoffSheet by model.meetingHandoffSheet.collectAsStateWithLifecycle()
    val meetingAttendance by model.meetingAttendance.collectAsStateWithLifecycle()
    val confirmedFacts by model.confirmedFacts.collectAsStateWithLifecycle()
    val relationshipRemoval by model.relationshipRemoval.collectAsStateWithLifecycle()
    val relationshipConfirmed by model.relationshipConfirmed.collectAsStateWithLifecycle()
    val allowBusyKey by model.allowBusyKey.collectAsStateWithLifecycle()
    val allowFailure by model.allowFailure.collectAsStateWithLifecycle()
    val projectLessons by model.projectLessons.collectAsStateWithLifecycle()
    val projectTreeWork by model.projectTreeWork.collectAsStateWithLifecycle()
    val sessionFlow = remember(model) { model.sessions?.sessions ?: flowOf(emptyList<Session>()) }
    val machineFlow = remember(model) { model.sessions?.machines ?: flowOf(emptyList<Machine>()) }
    val sessionRows by sessionFlow.collectAsStateWithLifecycle(initialValue = emptyList())
    val machineRows by machineFlow.collectAsStateWithLifecycle(initialValue = emptyList())
    val meetingTargets = remember(sessionRows, machineRows, model.namespace) {
        meetingHandoffTargets(sessionRows, machineRows, model.namespace)
    }
    val listState = rememberLazyListState()
    val scrolls = rememberCoroutineScope()
    var allLog by rememberSaveable(page.scope?.path) { mutableStateOf(false) }
    var allMatches by rememberSaveable(page.scope?.path) { mutableStateOf(false) }
    var allLessons by rememberSaveable(page.scope?.path) { mutableStateOf(false) }
    var inboxDoneShown by rememberSaveable(page.scope?.path) { mutableStateOf(false) }
    var recent by rememberSaveable(page.scope?.path) { mutableStateOf(false) }
    var openLinks by rememberSaveable(page.scope?.path) { mutableStateOf(listOf<String>()) }
    var editing by rememberSaveable(page.scope?.path) { mutableStateOf(false) }
    var showMoveProject by remember(page.scope) { mutableStateOf(false) }
    var showRenameProject by remember(page.scope) { mutableStateOf(false) }
    var editingMilestone by remember(page.scope) { mutableStateOf<Pair<Boolean, KnowledgeMilestone?>>(false to null) }
    var openPoint by remember(page.scope) { mutableStateOf<Pair<TopicPoint, List<String>>?>(null) }
    val defaultQuestion = stringResource(R.string.knowledge_ui_question_default)
    var question by rememberSaveable(page.scope?.path) { mutableStateOf(defaultQuestion) }
    var linkMessage by remember(page.scope) { mutableStateOf<String?>(null) }
    val currentOpenLink by rememberUpdatedState(openLinkInApp)
    val context = LocalContext.current
    val resources = LocalResources.current
    val uriHandler = remember(page.scope) {
        object : UriHandler {
            override fun openUri(uri: String) {
                val parsed = runCatching { URI(uri) }.getOrNull()
                if (parsed != null && parsed.scheme?.lowercase() in setOf("http", "https") && !parsed.host.isNullOrBlank() && parsed.userInfo == null) {
                    currentOpenLink(uri)
                } else linkMessage = resources.getString(R.string.knowledge_ui_link_unsupported)
            }
        }
    }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    DisposableEffect(model, lifecycle) {
        var away = false
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_PAUSE, Lifecycle.Event.ON_STOP -> away = true
                Lifecycle.Event.ON_START, Lifecycle.Event.ON_RESUME -> if (away) {
                    away = false
                    model.onForegroundResume()
                }
                else -> Unit
            }
        }
        lifecycle.addObserver(observer)
        onDispose { lifecycle.removeObserver(observer) }
    }
    LaunchedEffect(model, lifecycle, navigator) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            // The Persona page shows the current assistant's main conversation; another assistant's opens by itself.
            model.handoffs.collect { handoff ->
                val main = handoff.main
                if (main == null) navigator.selectTab(AppTab.Persona)
                else navigator.navigate(ChatRoute(main.machineId, main.sessionId, ConversationKind.Assistant))
            }
        }
    }
    LaunchedEffect(tagging.saved) { if (tagging.saved > 0) editing = false }
    // While the hub writes a recording's minutes, the page reads it again every few seconds (as the web's, every 5 s).
    // What this recording's page may do and say here, worked out once and handed down (#15214).
    val access = remember(page.detail?.paused, recordingOn) { RecordingAccess.of(page.detail, recordingOn) }
    val minutesPending = minutesPolled(page.detail, access)
    LaunchedEffect(minutesPending, lifecycle) {
        if (minutesPending) lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            while (true) { delay(MinutesPollMillis); model.refresh() }
        }
    }
    val minutesCopied = stringResource(R.string.knowledge_ui_minutes_copied)
    val copyText = rememberCopy()
    val detail = page.detail
    val entry = detail?.entry()
    val canHand = access.writes && detail?.let { meetingHandoffEligible(it, meetingTargets) } == true
    val latestHandoff = newerMeetingHandoff(meetingWork.made, latestMeetingHandoff(detail?.meta, model.namespace))
    val handoffOpen = handoffSheet != null
    fun showHandoff(again: MeetingHandoff?) { model.showMeetingHandoff(again) }
    val kindName = KnowledgeKind.fromWire(detail?.kind.orEmpty())?.label().orEmpty()
    fun startAgent(detail: KnowledgeDetail) {
        val start = agentStart(detail, kindName)
        if (onNewAgent != null) { onNewAgent(start); return }
        // Until the shell can open "New session" with these filled in: the context goes on the clipboard and Agents opens.
        copyText(start.prompt, start.cwd?.let { resources.getString(R.string.knowledge_ui_context_copied_dir, pathTail(it)) }
            ?: resources.getString(R.string.knowledge_ui_context_copied))
        navigator.selectTab(AppTab.Agents)
    }
    CompositionLocalProvider(LocalUriHandler provides uriHandler) {
        JListPage(entry?.name ?: stringResource(R.string.knowledge_ui_detail_title), onBack = navigator::back,
            refreshing = page.loading && detail != null, onRefresh = model::refresh, state = listState,
            actions = {
                if (canHand) JIconButton(PersonaIcons.handToAI, stringResource(R.string.knowledge_ui_handoff_title), { showHandoff(null) })
                JIconButton(PhIcons.Hash, stringResource(R.string.knowledge_ui_tag_action), { model.dismissTagError(); editing = true }, enabled = detail != null)
                JIconButton(PhIcons.ArrowClockwise, stringResource(R.string.knowledge_ui_refresh_detail), model::refresh, enabled = !page.loading)
            }) {
            when {
                !page.paired -> item("unpaired") {
                    JEmptyState(stringResource(R.string.knowledge_ui_unpaired_title), stringResource(R.string.knowledge_ui_unpaired_detail))
                }
                detail == null && page.message != null -> item("error") {
                    KnowledgeFailure(R.string.knowledge_ui_entry_error, requireNotNull(page.message), model::refresh)
                }
                detail == null || entry == null -> item("loading") { JLoading() }
                else -> {
                    // A reload that failed keeps the entry; this says it could not be read again (#3991).
                    page.message?.let { message -> item("reload-error") { JNotice(stringResource(message), Modifier.padding(vertical = Tokens.Space.s), status = Status.NeedsYou) } }
                    item("header", contentType = "header") {
                        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                            val activeQuery = page.query?.takeIf { it.isNotBlank() }
                            if (activeQuery != null) {
                                Text(
                                    highlightedText(entry.name, activeQuery),
                                    style = PersonaTheme.type.title,
                                    color = PersonaTheme.palette.ink,
                                    modifier = Modifier.testTag("knowledge-detail-highlighted-title"),
                                )
                            }
                            EntryMetadata(entry, allTags = true)
                            entry.oneLine?.takeIf { it.isNotBlank() }?.let {
                                Text(highlightedText(it, activeQuery), style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
                            }
                            // A field of the page: the chat's composer frame brings its own inset (and the board's rule
                            // across the page), so it stood out of line with the tags and the buttons.
                            JTextField(question, { question = it }, placeholder = stringResource(R.string.knowledge_ui_ask_placeholder), enabled = !sending.busy)
                            Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                                JButton(stringResource(R.string.knowledge_ui_ask), { model.ask(question, kindName) }, Modifier.weight(1f), icon = PhIcons.Sparkle,
                                    enabled = question.isNotBlank(), loading = sending.busy, loadingText = stringResource(R.string.knowledge_ui_asking))
                                if (entry.isProject) JButton(stringResource(R.string.knowledge_ui_start_agent), { startAgent(detail) }, Modifier.weight(1f),
                                    kind = JButtonKind.Secondary, icon = PhIcons.Robot)
                            }
                            sending.message?.let { JNotice(stringResource(it)) }
                            linkMessage?.let { JNotice(it) }
                        }
                    }
                    val activeQuery = page.query?.takeIf { it.isNotBlank() }
                    if (activeQuery != null && page.matches != null) {
                        searchMatchesSection(
                            matches = page.matches.orEmpty(),
                            query = activeQuery,
                            showAll = allMatches,
                            onToggleAll = { allMatches = !allMatches },
                        )
                    }
                    latestHandoff?.let { handoff ->
                        item("meeting-handoff", contentType = "meeting-handoff") {
                            MeetingHandoffRow(handoff, navigator,
                                modifier = if (handoffOpen) Modifier.clearAndSetSemantics {} else Modifier,
                                onRetry = if (canHand) { { showHandoff(handoff) } } else null)
                        }
                    }
                    agents(page.agents, navigator)
                    if (detail.kind == KnowledgeKind.Chats.wire && page.inbox.isNotEmpty()) {
                        chatInboxSection(
                            items = page.inbox,
                            doneShown = inboxDoneShown,
                            onToggleDone = { inboxDoneShown = !inboxDoneShown },
                            navigator = navigator,
                            owner = model.owner,
                        )
                    }
                    if (detail.kind == KnowledgeKind.Topics.wire) {
                        topicMetaSection(detail.topicMeta)
                        topicPoints(detail, entry.name) { point, crumbs -> openPoint = point to crumbs }
                    }
                    val recording = entry.isRecording
                    val facts = if (recording) RecordingFacts.of(detail.meta, detail.attendance) else null
                    facts?.let { recordingFacts(it, meetingAttendance, access.writes, model::setMeetingAttendance) }
                    detail.importedMeeting?.let { imported ->
                        item("imported-notes", contentType = "row") {
                            JGroupItem(GroupPosition.Single) {
                                JRow(importedNotesTitle(imported.source), modifier = Modifier.testTag("knowledge-imported-notes"),
                                    leadingIcon = PersonaIcons.link, onClick = { currentOpenLink(imported.url) })
                            }
                        }
                    }
                    if (detail.kind == KnowledgeKind.Projects.wire) {
                        page.tree?.let { tree ->
                            projectTreeSection(
                                tree = tree,
                                work = projectTreeWork,
                                onOpenProject = { targetId, targetName ->
                                    navigator.open(KnowledgeEntry(KnowledgeKind.Projects.wire, targetId, targetName), model.owner)
                                },
                                onOpenMoveSheet = {
                                    model.dismissProjectTreeError()
                                    model.loadProjectMoveTargets()
                                    showMoveProject = true
                                },
                                onOpenRenameDialog = {
                                    model.dismissProjectTreeError()
                                    showRenameProject = true
                                },
                                onMoveChildOut = model::moveChildProjectOut,
                                onAddMilestone = {
                                    model.dismissProjectTreeError()
                                    editingMilestone = true to null
                                },
                                onEditMilestone = { ms ->
                                    model.dismissProjectTreeError()
                                    editingMilestone = true to ms
                                },
                                onUndo = model::undoProjectTree,
                                onDismissUndo = model::dismissProjectTreeUndo,
                                onDismissError = model::dismissProjectTreeError,
                            )
                        }
                    }
                    timeline(timeline(detail.log), allLog, activeQuery) { allLog = !allLog }
                    if (detail.kind == KnowledgeKind.Projects.wire) {
                        projectLessonsSection(
                            state = projectLessons,
                            showAll = allLessons,
                            onToggleAll = { allLessons = !allLessons },
                            onOpenEdit = model::openEditLesson,
                            onOpenDelete = model::openDeleteLesson,
                            onDismissNotice = model::dismissLessonNotice,
                        )
                    }
                    if (KnowledgeKind.fromWire(detail.kind) != null) {
                        confirmedFactsSection(
                            value = detail.confirmedFactsValue,
                            state = confirmedFacts,
                            query = activeQuery,
                            onStartEdit = model::startEditConfirmedFacts,
                            onDraftChange = model::updateConfirmedFactsDraft,
                            onSave = model::saveConfirmedFacts,
                            onRetryRefresh = model::retryConfirmedFactsRefresh,
                            onCancel = model::cancelEditConfirmedFacts,
                        )
                    }
                    // A topic's summary is its points as Markdown (for search and Persona): the page shows the points themselves.
                    val profileText = if (detail.kind == KnowledgeKind.Topics.wire) "" else profile(detail.summary, entry.oneLine)
                    // A card like the other sections (and iOS): bare text sat at the card edge, left of every heading.
                    if (profileText.isNotBlank()) item("profile", contentType = "markdown") {
                        JSectionHeader(stringResource(if (recording) R.string.knowledge_ui_recording_summary else R.string.knowledge_ui_profile))
                        JGroupItem(GroupPosition.Single) {
                            Box(Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.m)) {
                                ReadingContent { KnowledgeMarkdown(highlightMarkdownForQuery(profileText, activeQuery)) }
                            }
                        }
                    }
                    facts?.let { recordingBookmarks(it) }
                    relationshipsSection(
                        detail = detail,
                        entryName = entry.name,
                        openKinds = openLinks,
                        onToggleKind = { kind ->
                            openLinks = if (kind in openLinks) openLinks - kind else openLinks + kind
                        },
                        removalState = relationshipRemoval,
                        confirmation = relationshipConfirmed,
                        allowBusyKey = allowBusyKey,
                        allowFailure = allowFailure,
                        onStartRemove = model::startRemoveRelationship,
                        onReopenPending = model::reopenPendingRelationshipRemoval,
                        onAllowRemoved = model::allowRemovedLink,
                        navigator = navigator,
                        owner = model.owner,
                    )
                    dirs(detail.meta.strings("dirs"))
                    // A recording's minutes (#2738), right above its transcript as on iOS; a time scrolls to its line.
                    val lines = transcript(detail.segments)
                    facts?.let { recorded -> minutesView(detail, recorded, access)?.let { view ->
                        recordingMinutes(view, MinutesActions(
                            busy = minutesWork.busy || page.loading, message = minutesWork.message,
                            make = model::makeMinutes, add = model::addMinutesTodos,
                            copy = { markdown -> copyText(markdown, minutesCopied) },
                            jump = { at -> segmentAt(lines, at)?.let { index -> scrolls.launch { listState.scrollToKey(segmentKey(index)) } } },
                            dismiss = model::dismissMinutesMessage,
                            share = { markdown ->
                                val send = Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, markdown)
                                    .putExtra(Intent.EXTRA_SUBJECT, entry?.name.orEmpty())
                                val _ = runCatching { context.startActivity(Intent.createChooser(send, null)) }
                            },
                        )) { at -> minutesClock(recorded, at) }
                    } }
                    // A recording's `recent` is its transcript as text: the transcript below shows it line by line.
                    facts?.let { recordingTranscript(it, lines) }
                    if (!recording && !detail.recent.isNullOrBlank()) {
                        chatRecentMessagesSection(
                            recentText = detail.recent.orEmpty(),
                            inboxItems = if (detail.kind == KnowledgeKind.Chats.wire) page.inbox else emptyList(),
                            expanded = recent,
                            onToggle = { recent = !recent },
                            query = activeQuery,
                            navigator = navigator,
                            owner = model.owner,
                        )
                    }
                    item("path", contentType = "text") {
                        JSectionHeader(stringResource(R.string.knowledge_ui_directory))
                        JGroupItem(GroupPosition.Single) {
                            SelectionContainer {
                                Text(detail.path, style = PersonaTheme.type.code, color = PersonaTheme.palette.ink2,
                                    modifier = Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.m))
                            }
                        }
                        Note(stringResource(R.string.knowledge_ui_directory_note))
                    }
                }
            }
        }
    }
    openPoint?.let { (point, crumbs) ->
        PointSheet(point, crumbs, detail?.links.orEmpty(), { source -> openPoint = null; navigator.open(source, model.owner) }, { openPoint = null })
    }
    if (editing && entry != null) {
        if (detail?.kind == KnowledgeKind.Topics.wire) {
            KnowledgeTopicEditor(entry, detail, tagging, onSave = model::saveTags, onDismiss = { editing = false })
        } else {
            KnowledgeTagEditor(entry, tagging, onSave = model::saveTags, onDismiss = { editing = false })
        }
    }
    if (handoffOpen && access.writes && detail != null && meetingTargets.isNotEmpty()) {
        MeetingHandoffSheet(meetingTargets, machineRows, meetingHandoffTranscriptOffered(detail), handoffSheet?.again, meetingWork,
            onSend = model::handOff,
            onDismiss = model::dismissMeetingHandoff)
    }
    relationshipRemoval?.takeIf { it.dialogOpen }?.let { relState ->
        RelationshipRemovalDialog(
            state = relState,
            onLockListsChange = model::setRelationshipLockLists,
            onConfirmRemove = model::confirmRemoveRelationship,
            onRetryRead = model::retryRelationshipReadback,
            onDismiss = model::dismissRelationshipDialog,
        )
    }
    if (projectLessons.editing != null) {
        EditProjectLessonSheet(
            state = projectLessons,
            onDraftChange = model::updateEditLessonDraft,
            onSave = model::saveEditLesson,
            onDismiss = model::closeEditLesson,
        )
    }
    if (projectLessons.deleting != null) {
        DeleteProjectLessonDialog(
            state = projectLessons,
            onConfirm = model::confirmDeleteLesson,
            onDismiss = model::closeDeleteLesson,
        )
    }
    if (showMoveProject && detail != null) {
        MoveProjectSheet(
            projectId = detail.id,
            work = projectTreeWork,
            onPickTarget = { targetId, targetName ->
                showMoveProject = false
                model.moveProject(targetId, targetName)
            },
            onRetryLoad = model::loadProjectMoveTargets,
            onDismiss = { showMoveProject = false },
        )
    }
    if (showRenameProject && entry != null) {
        RenameProjectDialog(
            initialName = entry.name,
            busy = projectTreeWork.busy,
            error = projectTreeWork.error,
            onSave = { nextName ->
                model.renameProject(nextName) { showRenameProject = false }
            },
            onDismiss = { showRenameProject = false },
        )
    }
    if (editingMilestone.first && detail != null) {
        val currentMs = editingMilestone.second
        MilestoneEditorSheet(
            initial = currentMs,
            busy = projectTreeWork.busy,
            error = projectTreeWork.error,
            onSave = { edit ->
                val doneRes = if (edit.id == null) R.string.knowledge_ui_tree_milestone_added else R.string.knowledge_ui_tree_milestone_saved
                model.saveMilestone(edit, doneRes) { editingMilestone = false to null }
            },
            onRemove = currentMs?.id?.takeIf { it.isNotBlank() }?.let {
                { msId ->
                    model.saveMilestone(
                        KnowledgeMilestoneEdit(id = msId, remove = true),
                        R.string.knowledge_ui_tree_milestone_removed,
                    ) { editingMilestone = false to null }
                }
            },
            onDismiss = { editingMilestone = false to null },
        )
    }
}

/** "Agents on this project": the hub's live sessions in the project's code directories; a tap opens the conversation. */
private fun LazyListScope.agents(agents: List<Session>, navigator: Navigator) {
    if (agents.isEmpty()) return
    item("agents-header", contentType = "section") { JSectionHeader(stringResource(R.string.knowledge_ui_agents), count = agents.size) }
    itemsIndexed(agents, key = { _, session -> "agent/${session.key.path}" }, contentType = { _, _ -> "agent" }) { index, session ->
        val status = session.agentState.status()
        AgentRow(session.displayTitle, status, onClick = { navigator.navigate(ChatRoute(session.machineId, session.sessionId, ConversationKind.Agent)) },
            position = GroupPosition.of(index, agents.size), preview = session.workLine(java.time.Instant.now())?.text() ?: session.lastText, statusText = status.localizedLabel,
            agent = session.agentLabel.takeIf { session.agent == "codex" || isTraeCliId(session.agent) },
            facts = listOf(RowFact(listOf(session.machineId, session.folderName).filter { it.isNotBlank() }.joinToString(" / "))))
    }
}

private fun AgentState.status(): Status = when (this) {
    AgentState.NeedsYou -> Status.NeedsYou
    AgentState.Unread -> Status.Unread
    AgentState.Working -> Status.Working
    AgentState.Idle -> Status.Idle
    AgentState.Unknown -> Status.Unknown
    AgentState.Offline -> Status.Offline
}

/** Newest first; the newest in the accent; "Show all" past the first few. */
private fun LazyListScope.timeline(lines: List<KnowledgeLogLine>, all: Boolean, query: String? = null, toggle: () -> Unit) {
    if (lines.isEmpty()) return
    val more = lines.size > LOG_SHOWN
    val shown = if (all) lines else lines.take(LOG_SHOWN)
    val count = shown.size + if (more) 1 else 0
    item("timeline-header", contentType = "section") { JSectionHeader(stringResource(R.string.knowledge_ui_timeline), count = lines.size) }
    itemsIndexed(shown, key = { index, _ -> "log/$index" }, contentType = { _, _ -> "log" }) { index, line ->
        JGroupItem(GroupPosition.of(index, count)) { TimelineLine(line, newest = index == 0, query = query) }
    }
    if (more) item("timeline-more", contentType = "row") {
        JGroupItem(GroupPosition(first = false, last = true)) {
            JRow(if (all) stringResource(R.string.knowledge_ui_collapse)
                else pluralStringResource(R.plurals.knowledge_ui_show_all, lines.size, lines.size), onClick = toggle, chevron = false)
        }
    }
}

@Composable
private fun TimelineLine(line: KnowledgeLogLine, newest: Boolean, query: String? = null) {
    val palette = PersonaTheme.palette
    JRow {
        JStatusDot(if (newest) Status.Working else Status.Idle, Modifier.align(Alignment.Top).padding(top = Tokens.Space.s))
        Spacer(Modifier.width(Tokens.Space.m))
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            if (line.whenText.isNotEmpty() || line.source.isNotEmpty()) Text(
                buildAnnotatedString {
                    if (line.whenText.isNotEmpty()) withStyle(SpanStyle(color = if (newest) palette.accent else palette.ink2, fontWeight = FontWeight.SemiBold)) {
                        append(line.shortWhen())
                    }
                    if (line.whenText.isNotEmpty() && line.source.isNotEmpty()) append("  ")
                    if (line.source.isNotEmpty()) withStyle(SpanStyle(color = palette.ink3)) { append(line.source) }
                },
                style = PersonaTheme.type.caption, maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            Text(highlightedText(line.text, query), style = PersonaTheme.type.body, color = palette.ink)
        }
    }
}

/** "Recording": when it started, how long, on which device, in which language, Persona's role; "Transcribing" until the transcript is done. */
private fun LazyListScope.recordingFacts(
    facts: RecordingFacts,
    attendance: MeetingAttendanceState,
    recordingWritable: Boolean,
    onSelectAttendance: (MeetingAttendanceRole) -> Unit,
) {
    item("recording-header", contentType = "section") { JSectionHeader(stringResource(R.string.knowledge_ui_recording_info)) }
    item("recording-facts", contentType = "facts") {
        val locale = currentLocale
        val started = remember(facts.startedAt, locale) { facts.startedAt?.let { LocalizedFormats.format(it, LocalizedFormats.DATE_TIME, locale) } }
        val language = remember(facts.language, locale) { languageName(facts.language, locale) }
        val rows = buildList<Pair<String, String>> {
            started?.let { add(stringResource(R.string.knowledge_ui_recording_started) to it) }
            facts.length?.let { add(stringResource(R.string.knowledge_ui_recording_duration) to it.label()) }
            recordingDevice(facts.device)?.let { add(stringResource(R.string.knowledge_ui_recording_device) to it.label()) }
            language?.let { add(stringResource(R.string.knowledge_ui_recording_language) to it) }
        }
        val shownRole = attendance.shown(facts.attendance)
        val switchable = shownRole != null && attendance.offersSwitch(
            recordingEnded = facts.ended || facts.trimmed,
            recordingWritable = recordingWritable,
        )
        val hasPersonaRow = shownRole != null
        val count = rows.size + (if (hasPersonaRow) 1 else 0) + (if (facts.complete) 0 else 1)
        Column {
            rows.forEachIndexed { index, (title, value) ->
                JGroupItem(GroupPosition.of(index, count)) { JRow(title, value = value) }
            }
            if (shownRole != null) {
                JGroupItem(GroupPosition.of(rows.size, count)) {
                    MeetingAttendanceRow(
                        role = shownRole,
                        switchable = switchable,
                        busy = attendance.busy,
                        problem = attendance.problem,
                        onSelect = onSelectAttendance,
                    )
                }
            }
            if (!facts.complete) JGroupItem(GroupPosition.of(rows.size + if (hasPersonaRow) 1 else 0, count)) {
                JRow(stringResource(R.string.knowledge_ui_recording_transcribing), subtitle = stringResource(R.string.knowledge_ui_recording_transcribing_note),
                    leading = { JStatusDot(Status.Working) })
            }
        }
    }
}

/** "Bookmarks": the marks set while recording, at the time they were set. */
private fun LazyListScope.recordingBookmarks(facts: RecordingFacts) {
    if (facts.bookmarks.isEmpty()) return
    item("bookmarks-header", contentType = "section") { JSectionHeader(stringResource(R.string.knowledge_ui_recording_bookmarks), count = facts.bookmarks.size) }
    itemsIndexed(facts.bookmarks, key = { index, _ -> "bookmark/$index" }, contentType = { _, _ -> "bookmark" }) { index, mark ->
        JGroupItem(GroupPosition.of(index, facts.bookmarks.size)) {
            JRow(mark.label ?: stringResource(R.string.knowledge_ui_recording_bookmark), leadingIcon = PhIcons.BookmarkSimple,
                value = clockText(facts, mark.at))
        }
    }
}

/** The whole transcript, a row per line with its wall-clock time; each line's text can be selected and copied. */
private fun LazyListScope.recordingTranscript(facts: RecordingFacts, segments: List<KnowledgeSegment>) {
    item("transcript-header", contentType = "section") {
        JSectionHeader(stringResource(R.string.knowledge_ui_recording_transcript), count = segments.size.takeIf { it > 0 })
    }
    if (segments.isEmpty()) {
        item("transcript-empty", contentType = "row") {
            JGroupItem(GroupPosition.Single) { JRow(stringResource(R.string.knowledge_ui_recording_no_transcript), leadingIcon = PhIcons.Microphone) }
        }
        return
    }
    itemsIndexed(segments, key = { index, _ -> segmentKey(index) }, contentType = { _, _ -> "segment" }) { index, segment ->
        JGroupItem(GroupPosition.of(index, segments.size)) {
            JRow {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    clockText(facts, segment.start)?.let {
                        Text(it, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3, maxLines = 1)
                    }
                    SelectionContainer {
                        ReadingContent { Text(segment.text.trim(), style = PersonaTheme.type.body, color = PersonaTheme.palette.ink) }
                    }
                }
            }
        }
    }
}

/** [offset] seconds into the recording as the phone's clock reads it, with seconds (14:03:27). */
@Composable
private fun clockText(facts: RecordingFacts, offset: Double): String? {
    val locale = currentLocale
    return remember(facts.startedAt, offset, locale) {
        facts.clock(offset)?.let { LocalizedFormats.format(it, LocalizedFormats.TIME_SECONDS, locale) }
    }
}

/** A BCP 47 tag (zh-CN) in the page's language (Chinese (China)); the tag itself when the phone has no name for it. */
private fun languageName(tag: String, locale: java.util.Locale): String? {
    val trimmed = tag.trim().takeIf { it.isNotEmpty() } ?: return null
    return java.util.Locale.forLanguageTag(trimmed).getDisplayName(locale).takeIf { it.isNotBlank() } ?: trimmed
}

@Composable
private fun RecordingDevice.label(): String = stringResource(when (this) {
    RecordingDevice.Phone -> R.string.knowledge_ui_recording_phone
    RecordingDevice.Watch -> R.string.knowledge_ui_recording_watch
    RecordingDevice.Lark -> R.string.knowledge_ui_recording_lark
})

@Composable
private fun RecordingLength.label(): String = when (this) {
    is RecordingLength.Hours -> stringResource(R.string.knowledge_ui_duration_hours, hours.toInt(), minutes.toInt())
    is RecordingLength.Minutes -> stringResource(R.string.knowledge_ui_duration_minutes, minutes.toInt(), seconds.toInt())
    is RecordingLength.Seconds -> stringResource(R.string.knowledge_ui_duration_seconds, seconds.toInt())
}

/** A project's code directories: the path's last folders, and the machine they are on. */
private fun LazyListScope.dirs(dirs: List<String>) {
    if (dirs.isEmpty()) return
    item("dirs-header", contentType = "section") { JSectionHeader(stringResource(R.string.knowledge_ui_code_dirs), count = dirs.size) }
    itemsIndexed(dirs, key = { index, _ -> "dir/$index" }, contentType = { _, _ -> "dir" }) { index, dir ->
        val (machine, path) = dirParts(dir)
        JGroupItem(GroupPosition.of(index, dirs.size)) { JRow(path, subtitle = machine, leadingIcon = PhIcons.FolderSimple) }
    }
}

@Composable
internal fun Note(text: String) {
    Text(text, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3,
        modifier = Modifier.padding(horizontal = rowPadding).padding(top = Tokens.Space.s, bottom = Tokens.Space.xs))
}

@Composable
private fun KnowledgeMarkdown(text: String) {
    val parsed by produceState<MarkdownState?>(null, text) {
        value = withContext(Dispatchers.Default) { parseMarkdown(MathMarkdown.rewrite(text), flavour = PersonaGfmFlavourDescriptor()) }
    }
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val body = type.body
    val formulas = rememberMathImages()
    SelectionContainer {
        // The conversation's look (ChatMarkdown, FileMarkdown): the library's own Material styles drew small bullets
        // sitting above the line and headings bigger than the page title.
        parsed?.let {
            Markdown(it, modifier = Modifier.fillMaxWidth(), imageTransformer = formulas,
                colors = markdownColor(text = palette.ink, codeBackground = palette.sunken, inlineCodeBackground = palette.sunken,
                    dividerColor = palette.line, tableBackground = palette.surface, darkTheme = palette.dark,
                    highlightText = palette.onMarker, highlightBackground = palette.marker),
                typography = markdownTypography(h1 = type.largeTitle, h2 = type.title, h3 = type.headline,
                    h4 = type.bodyStrong, h5 = type.callout, h6 = type.caption,
                    text = body, paragraph = body, code = type.code, inlineCode = type.code,
                    quote = type.callout.copy(color = palette.ink2), ordered = body,
                    bullet = body, list = body, table = body, alertTitle = type.bodyStrong,
                    textLink = TextLinkStyles(SpanStyle(color = palette.accent, textDecoration = TextDecoration.Underline))),
                components = markdownComponents(
                    orderedList = { model -> MarkdownOrderedList(model.content, model.node, depth = model.listDepth,
                        markerModifier = { firstBaselineAligned().padding(end = Tokens.Space.s) },
                        listModifier = { firstBaselineAligned(Modifier.weight(1f)) }) },
                    unorderedList = { model -> MarkdownBulletList(model.content, model.node, depth = model.listDepth,
                        markerModifier = { firstBaselineAligned().padding(end = Tokens.Space.s) },
                        listModifier = { firstBaselineAligned(Modifier.weight(1f)) }) },
                    codeFence = { model ->
                        MarkdownFence(model.content.substring(model.node.startOffset, model.node.endOffset)) { CurrentComponentsBridge.codeFence(model) }
                    },
                ))
        } ?: Text(text, style = body, color = palette.ink)
    }
}

/** [entry]'s page, kept [manager]'s (the assistant whose knowledge base listed it, or the entry's page it was linked from). */
internal fun Navigator.open(entry: KnowledgeEntry, manager: String?, query: String? = null) {
    KnowledgeKind.fromWire(entry.kind)?.let { navigate(KnowledgeDetailRoute(it, entry.id, manager, query?.takeIf { q -> q.isNotBlank() })) }
}

@Composable
internal fun KnowledgeFailure(title: Int, message: Int, retry: (() -> Unit)?) {
    val disabled = message == R.string.knowledge_ui_disabled_text
    RetryState(stringResource(if (disabled) R.string.knowledge_ui_disabled_title else title),
        stringResource(message), retry.takeUnless { disabled })
}

@Composable internal fun RetryState(title: String, message: String, retry: (() -> Unit)?) {
    JEmptyState(title, message, action = retry?.let { { JButton(stringResource(R.string.knowledge_ui_retry), it, kind = JButtonKind.Secondary) } })
}

/** A kind's words: its name, and the empty list and the related entries that say it. */
private class KindWords(@StringRes val name: Int, @StringRes val empty: Int, @StringRes val emptyTag: Int, @StringRes val linked: Int,
    val icon: PhIcon? = null)

private val KnowledgeKind.words: KindWords
    get() = when (this) {
        KnowledgeKind.Projects -> KindWords(R.string.knowledge_ui_kind_projects, R.string.knowledge_ui_empty_projects,
            R.string.knowledge_ui_empty_tag_projects, R.string.knowledge_ui_linked_projects)
        KnowledgeKind.Topics -> KindWords(R.string.knowledge_ui_kind_topics, R.string.knowledge_ui_empty_topics,
            R.string.knowledge_ui_empty_tag_topics, R.string.knowledge_ui_linked_topics, icon = PersonaIcons.topic)
        KnowledgeKind.Chats -> KindWords(R.string.knowledge_ui_kind_chats, R.string.knowledge_ui_empty_chats,
            R.string.knowledge_ui_empty_tag_chats, R.string.knowledge_ui_linked_chats)
        KnowledgeKind.People -> KindWords(R.string.knowledge_ui_kind_people, R.string.knowledge_ui_empty_people,
            R.string.knowledge_ui_empty_tag_people, R.string.knowledge_ui_linked_people)
        KnowledgeKind.Docs -> KindWords(R.string.knowledge_ui_kind_docs, R.string.knowledge_ui_empty_docs,
            R.string.knowledge_ui_empty_tag_docs, R.string.knowledge_ui_linked_docs)
        KnowledgeKind.Meetings -> KindWords(R.string.knowledge_ui_kind_meetings, R.string.knowledge_ui_empty_meetings,
            R.string.knowledge_ui_empty_tag_meetings, R.string.knowledge_ui_linked_meetings)
        KnowledgeKind.Events -> KindWords(R.string.knowledge_ui_kind_events, R.string.knowledge_ui_empty_events,
            R.string.knowledge_ui_empty_tag_events, R.string.knowledge_ui_linked_events)
        KnowledgeKind.Recordings -> KindWords(R.string.knowledge_ui_kind_recordings, R.string.knowledge_ui_empty_recordings,
            R.string.knowledge_ui_empty_tag_recordings, R.string.knowledge_ui_linked_recordings, icon = PhIcons.Microphone)
    }

/** The kind's name in the page's language ("Projects" in English, the Chinese or Japanese word otherwise). */
@Composable
internal fun KnowledgeKind.label(): String = stringResource(words.name)

@Composable
private fun KnowledgeHitSource.label(): String = when (this) {
    is KnowledgeHitSource.Messages -> stringResource(R.string.knowledge_ui_source_messages, day)
    KnowledgeHitSource.Profile -> stringResource(R.string.knowledge_ui_profile)
    KnowledgeHitSource.Timeline -> stringResource(R.string.knowledge_ui_timeline)
    KnowledgeHitSource.Details -> stringResource(R.string.knowledge_ui_source_info)
    KnowledgeHitSource.Transcript -> stringResource(R.string.knowledge_ui_recording_transcript)
    is KnowledgeHitSource.File -> name
}

/** How often a recording's page reads it again while its minutes are being written. */
internal const val MinutesPollMillis = 5_000L
