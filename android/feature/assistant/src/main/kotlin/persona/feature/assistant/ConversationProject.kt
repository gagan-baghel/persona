package persona.feature.assistant

import android.content.res.Resources
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantGovernanceBounds
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantRefused
import persona.core.contracts.api.ConversationProject
import persona.core.contracts.api.DirectionNotesConflictException
import persona.core.contracts.api.KnowledgeEntry
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.KnowledgeRepository
import persona.core.contracts.api.RequestManager
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.failureReasonText
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.stableAlpha
import persona.core.hub.HubFailure
import java.text.Collator
import java.util.Locale

/** One selectable knowledge-base project row in [ConversationProjectDialog] (#31854). */
internal data class ConversationProjectChoice(
    val slug: String,
    val name: String,
    val suggested: Boolean = false,
    val current: Boolean = false,
)

private val IgnoredProjectExtraPattern = Regex("·\\s*ignored$")

/**
 * Converts knowledge-base project entries into selectable choices, filtering out ignored entries
 * (matching Web `todoProjectsOf` in `web/src/lib/todo-projects.ts`).
 */
internal fun knowledgeProjectsOf(items: List<KnowledgeEntry>): List<ConversationProjectChoice> =
    items
        .filterNot { IgnoredProjectExtraPattern.containsMatchIn(it.extra.orEmpty()) }
        .mapNotNull { entry ->
            val slug = entry.id.trim()
            if (slug.isEmpty()) null
            else ConversationProjectChoice(slug = slug, name = entry.name.trim().ifEmpty { slug })
        }

/**
 * Builds the ordered, deduplicated choices for [ConversationProjectDialog] (#31854, aligned with Web
 * `conversationProjectChoices`):
 * 1. Currently bound project first (kept even when missing from [projects]).
 * 2. Hub suggestions next in the hub's order (marked [ConversationProjectChoice.suggested], only while unbound).
 * 3. Remaining knowledge-base projects sorted by display name.
 * All deduplicated by slug, then optionally filtered case-insensitively by [query] on name or slug.
 */
internal fun conversationProjectChoices(
    view: ConversationProject?,
    projects: List<ConversationProjectChoice>,
    query: String = "",
    locale: Locale = Locale.getDefault(),
): List<ConversationProjectChoice> {
    val out = mutableListOf<ConversationProjectChoice>()
    val seen = LinkedHashSet<String>()
    val bySlug = projects.associateBy { it.slug }
    val boundSlug = view?.project?.trim().orEmpty()
    val suggestedSlugs = view?.suggestions.orEmpty()
        .map { it.project.trim() }
        .filter(String::isNotEmpty)
        .toSet()

    fun add(slug: String, fallbackName: String) {
        val cleanSlug = slug.trim()
        if (cleanSlug.isEmpty() || !seen.add(cleanSlug)) return
        val fromList = bySlug[cleanSlug]
        val resolvedName = fromList?.name?.takeIf(String::isNotBlank)
            ?: fallbackName.takeIf(String::isNotBlank)
            ?: cleanSlug
        val isCurrent = boundSlug.isNotEmpty() && cleanSlug == boundSlug
        val isSuggested = !isCurrent && cleanSlug in suggestedSlugs
        out += ConversationProjectChoice(
            slug = cleanSlug,
            name = resolvedName,
            suggested = isSuggested,
            current = isCurrent,
        )
    }

    if (boundSlug.isNotEmpty()) {
        add(boundSlug, view?.name.orEmpty())
    }
    for (suggestion in view?.suggestions.orEmpty()) {
        add(suggestion.project, suggestion.name)
    }
    val collator = Collator.getInstance(locale)
    val sorted = projects.sortedWith(compareBy<ConversationProjectChoice, String>(collator) { it.name }.thenBy { it.slug })
    for (project in sorted) {
        add(project.slug, project.name)
    }

    val trimmedQuery = query.trim().lowercase(locale)
    if (trimmedQuery.isEmpty()) return out
    return out.filter { choice ->
        choice.name.lowercase(locale).contains(trimmedQuery) ||
            choice.slug.lowercase(locale).contains(trimmedQuery)
    }
}

/**
 * Whether the title menu may offer "Project…" for [session] (#31854, matching Web `AssistantChat.tsx`):
 * - Only for active, non-deleted Persona assistant conversations (`session.assistant`).
 * - Never for Agent sessions, the main conversation, or the built-in background supervisor.
 * - Requires [available] (management API wired and not demo mode).
 */
internal fun conversationProjectAllowed(
    session: Session?,
    available: Boolean,
    main: SessionKey?,
    backgroundSupervisor: String? = null,
): Boolean {
    if (!available || session == null) return false
    if (!session.assistant) return false
    if (session.sessionId.isBlank() || session.deleted) return false
    if (main != null && (session.key == main || session.sessionId == main.sessionId)) return false
    val background = backgroundSupervisor?.takeIf(String::isNotBlank)
    if (background != null && session.sessionId == background) return false
    return true
}

/** Preserves the server's error message on 400 / 403 / 404 / 409 refusals and falls back to [failureReasonText]. */
internal fun conversationProjectErrorText(error: Throwable, resources: Resources): String {
    if (error is AssistantRefused) {
        return error.message.orEmpty().ifBlank { failureReasonText(error).resolve(resources) }
    }
    val hub = generateSequence(error) { it.cause }.take(16).filterIsInstance<HubFailure>().firstOrNull()
    if (hub != null && hub.status in setOf(400, 403, 404, 409) && hub.message.isNotBlank() && !hub.message.startsWith("HTTP ")) {
        return hub.message
    }
    return failureReasonText(error).resolve(resources)
}

internal sealed interface ConversationProjectLoadState {
    data object Loading : ConversationProjectLoadState
    data object Unsupported : ConversationProjectLoadState
    data class Loaded(val view: ConversationProject) : ConversationProjectLoadState
    data class Failed(val message: String) : ConversationProjectLoadState
}

internal data class ConversationNotesConflict(
    val notes: String,
    val notesAt: String?,
)

internal data class ConversationNotesUiState(
    val loading: Boolean = true,
    val base: String = "",
    val text: String = "",
    val notesAt: String? = null,
    val saving: Boolean = false,
    val error: String? = null,
    val conflict: ConversationNotesConflict? = null,
)

/** In-memory unsaved standing-notes drafts keyed by conversation id so accidental dismiss or reopen never drops edits. */
internal object ConversationNotesDraftStore {
    private val drafts = java.util.concurrent.ConcurrentHashMap<String, String>()

    fun get(conversationId: String): String? = drafts[conversationId]

    fun put(conversationId: String, draft: String) {
        drafts[conversationId] = draft
    }

    fun remove(conversationId: String) {
        drafts.remove(conversationId)
    }

    fun clear() {
        drafts.clear()
    }
}

/**
 * Picker sheet for binding an assistant conversation to an optional knowledge-base project and editing its standing
 * notes (#31854, #40579, aligned with Web `ConversationProjectDialog.tsx`). Loads the conversation's binding/suggestions,
 * knowledge-base project list, and standing notes (`GET /api/v1/assistant/directions/{id}`) concurrently; 404 on legacy
 * hubs degrades cleanly to empty notes, and saving handles 409 `notes_changed` conflicts.
 */
@Composable
internal fun ConversationProjectDialog(
    session: SessionKey,
    management: AssistantManagement,
    knowledge: KnowledgeRepository?,
    onDismiss: () -> Unit,
    onSaved: (ConversationProject, String) -> Unit,
    onNotesSaved: (String) -> Unit = {},
    onProjectNotice: (String) -> Unit = {},
    managerId: String? = null,
) {
    val resources = LocalResources.current
    val configuration = LocalConfiguration.current
    val locale = remember(configuration) {
        if (configuration.locales.isEmpty) Locale.getDefault() else configuration.locales[0]
    }
    val scope = rememberCoroutineScope()
    val currentSession by rememberUpdatedState(session)
    val currentManagement by rememberUpdatedState(management)

    var loadState by remember(session, management) {
        mutableStateOf<ConversationProjectLoadState>(ConversationProjectLoadState.Loading)
    }
    var projects by remember(session, management, knowledge, managerId) {
        mutableStateOf<List<ConversationProjectChoice>>(emptyList())
    }
    var projectsLoading by remember(session, management, knowledge, managerId) {
        mutableStateOf(knowledge != null)
    }
    var query by remember(session, management) { mutableStateOf("") }
    var busyTarget by remember(session, management) { mutableStateOf<String?>(null) }
    var saveError by remember(session, management) { mutableStateOf<String?>(null) }
    var saveJob by remember(session, management) { mutableStateOf<Job?>(null) }
    var notesState by remember(session, management) {
        val cached = ConversationNotesDraftStore.get(session.sessionId).orEmpty()
        mutableStateOf(ConversationNotesUiState(text = cached))
    }
    var notesJob by remember(session, management) { mutableStateOf<Job?>(null) }

    DisposableEffect(session, management) {
        onDispose {
            saveJob?.cancel()
            saveJob = null
            notesJob?.cancel()
            notesJob = null
        }
    }

    LaunchedEffect(session, management, knowledge, managerId) {
        loadState = ConversationProjectLoadState.Loading
        projects = emptyList()
        projectsLoading = knowledge != null
        query = ""
        busyTarget = null
        saveError = null
        val initialDraft = ConversationNotesDraftStore.get(session.sessionId).orEmpty()
        notesState = ConversationNotesUiState(loading = true, text = initialDraft)

        launch {
            val next = try {
                val loaded = management.conversationProject(session)
                if (loaded == null) ConversationProjectLoadState.Unsupported
                else ConversationProjectLoadState.Loaded(loaded)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                ConversationProjectLoadState.Failed(conversationProjectErrorText(error, resources))
            }
            if (currentSession == session && currentManagement === management) {
                loadState = next
            }
        }

        launch {
            val nextNotes = try {
                val loaded = management.directionNotes(session.sessionId)
                val baseText = loaded?.notes.orEmpty()
                val cached = ConversationNotesDraftStore.get(session.sessionId)
                val restoredText = if (cached != null && cached != baseText) cached else {
                    ConversationNotesDraftStore.remove(session.sessionId)
                    baseText
                }
                ConversationNotesUiState(
                    loading = false,
                    base = baseText,
                    text = restoredText,
                    notesAt = loaded?.notesAt,
                )
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: UnsupportedOperationException) {
                val cached = ConversationNotesDraftStore.get(session.sessionId).orEmpty()
                ConversationNotesUiState(loading = false, text = cached)
            } catch (error: Exception) {
                val cached = ConversationNotesDraftStore.get(session.sessionId).orEmpty()
                ConversationNotesUiState(loading = false, text = cached, error = conversationProjectErrorText(error, resources))
            }
            if (currentSession == session && currentManagement === management) {
                notesState = nextNotes
            }
        }

        if (knowledge != null) {
            launch {
                val loadedProjects = try {
                    val entries = if (managerId != null) {
                        withContext(RequestManager(managerId)) { knowledge.list(KnowledgeKind.Projects).items }
                    } else {
                        knowledge.list(KnowledgeKind.Projects).items
                    }
                    knowledgeProjectsOf(entries)
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (_: Exception) {
                    emptyList()
                }
                if (currentSession == session && currentManagement === management) {
                    projects = loadedProjects
                    projectsLoading = false
                }
            }
        }
    }

    fun submit(projectSlug: String, displayName: String) {
        if (busyTarget != null || notesState.saving) return
        val targetSession = session
        val targetManagement = management
        busyTarget = projectSlug
        saveError = null
        saveJob = scope.launch {
            try {
                val updated = targetManagement.setConversationProject(targetSession, projectSlug)
                if (currentSession != targetSession || currentManagement !== targetManagement) return@launch
                loadState = ConversationProjectLoadState.Loaded(updated)
                val notice = if (projectSlug.isNotEmpty()) {
                    val label = updated.name.takeIf(String::isNotBlank)
                        ?: displayName.takeIf(String::isNotBlank)
                        ?: projectSlug
                    resources.getString(R.string.assistant_conversation_project_saved, label)
                } else {
                    resources.getString(R.string.assistant_conversation_project_cleared)
                }
                busyTarget = null
                // Keep the sheet open when standing notes have unsaved edits so saving/removing a project never drops the draft.
                if (notesState.text != notesState.base) {
                    onProjectNotice(notice)
                } else {
                    onSaved(updated, notice)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (currentSession == targetSession && currentManagement === targetManagement) {
                    saveError = conversationProjectErrorText(error, resources)
                    busyTarget = null
                }
            }
        }
    }

    fun submitNotes(expectedAt: String? = notesState.notesAt) {
        if (busyTarget != null || notesState.saving) return
        val submitted = notesState.text
        if (submitted.codePointCount(0, submitted.length) > AssistantGovernanceBounds.DIRECTION_NOTES_MAX) return
        if (notesState.conflict == null && submitted == notesState.base) return
        val targetSession = session
        val targetManagement = management
        notesState = notesState.copy(saving = true, error = null)
        notesJob = scope.launch {
            try {
                val saved = targetManagement.updateDirectionNotes(targetSession.sessionId, submitted, expectedAt)
                if (currentSession != targetSession || currentManagement !== targetManagement) return@launch
                val nextText = if (notesState.text == submitted) saved.notes else notesState.text
                if (nextText == saved.notes) {
                    ConversationNotesDraftStore.remove(targetSession.sessionId)
                } else {
                    ConversationNotesDraftStore.put(targetSession.sessionId, nextText)
                }
                notesState = notesState.copy(
                    saving = false,
                    base = saved.notes,
                    text = nextText,
                    notesAt = saved.notesAt,
                    conflict = null,
                    error = null,
                )
                onNotesSaved(resources.getString(R.string.assistant_conversation_notes_saved))
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (conflict: DirectionNotesConflictException) {
                if (currentSession == targetSession && currentManagement === targetManagement) {
                    notesState = notesState.copy(
                        saving = false,
                        conflict = ConversationNotesConflict(conflict.currentNotes, conflict.currentNotesAt),
                    )
                }
            } catch (error: Exception) {
                if (currentSession == targetSession && currentManagement === targetManagement) {
                    notesState = notesState.copy(
                        saving = false,
                        error = conversationProjectErrorText(error, resources),
                    )
                }
            }
        }
    }

    val loadedView = (loadState as? ConversationProjectLoadState.Loaded)?.view
    val choices = remember(loadedView, projects, query, locale) {
        if (loadedView == null) emptyList()
        else conversationProjectChoices(loadedView, projects, query, locale)
    }

    ConversationProjectSheetContent(
        loadState = loadState,
        projectsLoading = projectsLoading,
        choices = choices,
        query = query,
        onQueryChange = { query = it },
        busyTarget = busyTarget,
        saveError = saveError,
        onSelect = { choice -> submit(choice.slug, choice.name) },
        onRemove = { submit("", "") },
        onDismiss = onDismiss,
        notesState = notesState,
        onNotesChange = { next ->
            if (next == notesState.base) ConversationNotesDraftStore.remove(session.sessionId)
            else ConversationNotesDraftStore.put(session.sessionId, next)
            notesState = notesState.copy(text = next, error = null)
        },
        onConfirm = { submitNotes(notesState.conflict?.notesAt ?: notesState.notesAt) },
        onRestore = {
            notesState.conflict?.let { conflict ->
                ConversationNotesDraftStore.remove(session.sessionId)
                notesState = notesState.copy(
                    base = conflict.notes,
                    text = conflict.notes,
                    notesAt = conflict.notesAt,
                    conflict = null,
                    error = null,
                )
            }
        },
    )
}

@Composable
internal fun ConversationProjectSheetContent(
    loadState: ConversationProjectLoadState,
    projectsLoading: Boolean,
    choices: List<ConversationProjectChoice>,
    query: String,
    onQueryChange: (String) -> Unit,
    busyTarget: String?,
    saveError: String?,
    onSelect: (ConversationProjectChoice) -> Unit,
    onRemove: () -> Unit,
    onDismiss: () -> Unit,
    notesState: ConversationNotesUiState = ConversationNotesUiState(loading = false),
    onNotesChange: (String) -> Unit = {},
    onConfirm: () -> Unit = {},
    onRestore: () -> Unit = {},
) {
    val palette = PersonaTheme.palette
    val saving = busyTarget != null || notesState.saving
    val loadedView = (loadState as? ConversationProjectLoadState.Loaded)?.view
    val bound = loadedView?.project?.isNotBlank() == true
    val searchPlaceholder = stringResource(R.string.assistant_conversation_project_search)
    val notesCount = notesState.text.codePointCount(0, notesState.text.length)
    val notesOver = notesCount > AssistantGovernanceBounds.DIRECTION_NOTES_MAX
    val notesDirty = notesState.text != notesState.base

    JSheet(
        onDismiss = { if (!saving) onDismiss() },
        title = stringResource(R.string.assistant_conversation_project_title),
        dismissible = !saving,
        scrollable = true,
        modifier = Modifier.testTag("conversation-project-sheet"),
    ) {
        Text(
            text = stringResource(R.string.assistant_conversation_project_explain),
            style = PersonaTheme.type.caption,
            color = palette.ink3,
        )
        Spacer(Modifier.height(Tokens.Space.m))
        JTextField(
            value = query,
            onValueChange = onQueryChange,
            modifier = Modifier
                .fillMaxWidth()
                .testTag("conversation-project-search")
                .semantics { contentDescription = searchPlaceholder },
            placeholder = searchPlaceholder,
            leading = PersonaIcons.search,
            singleLine = true,
            enabled = !saving && loadState !is ConversationProjectLoadState.Unsupported,
            autofill = false,
        )
        Spacer(Modifier.height(Tokens.Space.m))

        when (loadState) {
            ConversationProjectLoadState.Loading -> {
                JInlineStatus(
                    text = stringResource(R.string.assistant_conversation_project_loading),
                    tone = InlineTone.Busy,
                    modifier = Modifier.testTag("conversation-project-loading"),
                )
            }
            ConversationProjectLoadState.Unsupported -> {
                JInlineStatus(
                    text = stringResource(R.string.assistant_conversation_project_unsupported),
                    tone = InlineTone.Caution,
                    modifier = Modifier.testTag("conversation-project-unsupported"),
                )
            }
            is ConversationProjectLoadState.Failed -> {
                JInlineStatus(
                    text = loadState.message,
                    tone = InlineTone.Failed,
                    modifier = Modifier.testTag("conversation-project-error"),
                )
            }
            is ConversationProjectLoadState.Loaded -> {
                when {
                    choices.isEmpty() && projectsLoading -> {
                        JInlineStatus(
                            text = stringResource(R.string.assistant_conversation_project_loading),
                            tone = InlineTone.Busy,
                            modifier = Modifier.testTag("conversation-project-loading"),
                        )
                    }
                    choices.isEmpty() -> {
                        Text(
                            text = stringResource(R.string.assistant_conversation_project_none),
                            style = PersonaTheme.type.callout,
                            color = palette.ink3,
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(vertical = Tokens.Space.s)
                                .testTag("conversation-project-empty"),
                        )
                    }
                    else -> {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .testTag("conversation-project-choices"),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            choices.forEach { choice ->
                                ConversationProjectChoiceRow(
                                    choice = choice,
                                    saving = saving,
                                    savingThis = busyTarget == choice.slug,
                                    onClick = { onSelect(choice) },
                                )
                            }
                        }
                    }
                }
            }
        }

        if (!saveError.isNullOrBlank()) {
            Spacer(Modifier.height(Tokens.Space.m))
            JInlineStatus(
                text = saveError,
                tone = InlineTone.Failed,
                modifier = Modifier.testTag("conversation-project-save-error"),
            )
        }

        Spacer(Modifier.height(Tokens.Space.m))
        JDivider()
        Spacer(Modifier.height(Tokens.Space.m))

        Text(
            text = stringResource(R.string.assistant_conversation_notes_title),
            style = PersonaTheme.type.label,
            color = palette.ink,
        )
        Spacer(Modifier.height(Tokens.Space.xxs))
        Text(
            text = stringResource(R.string.assistant_conversation_notes_explain),
            style = PersonaTheme.type.caption,
            color = palette.ink3,
        )
        notesState.conflict?.let {
            Spacer(Modifier.height(Tokens.Space.s))
            JInlineStatus(
                text = stringResource(R.string.assistant_governance_direction_notes_conflict),
                tone = InlineTone.Failed,
                modifier = Modifier.testTag("conversation-notes-conflict"),
            )
            Spacer(Modifier.height(Tokens.Space.xs))
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.assistant_governance_direction_notes_load_latest),
                    onClick = onRestore,
                    modifier = Modifier.weight(1f).testTag("conversation-notes-load-latest"),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    enabled = !saving,
                )
                JButton(
                    text = stringResource(R.string.assistant_governance_direction_notes_overwrite),
                    onClick = onConfirm,
                    modifier = Modifier.weight(1f).testTag("conversation-notes-overwrite"),
                    kind = JButtonKind.Destructive,
                    size = JButtonSize.Small,
                    enabled = !saving && !notesOver,
                    loading = notesState.saving,
                )
            }
        }
        Spacer(Modifier.height(Tokens.Space.s))
        JTextField(
            value = notesState.text,
            onValueChange = onNotesChange,
            modifier = Modifier
                .fillMaxWidth()
                .testTag("conversation-notes-field"),
            placeholder = if (notesState.loading) {
                stringResource(R.string.assistant_conversation_project_loading)
            } else {
                stringResource(R.string.assistant_governance_direction_notes_placeholder)
            },
            supportingText = if (notesOver) {
                stringResource(R.string.assistant_governance_direction_notes_too_long, AssistantGovernanceBounds.DIRECTION_NOTES_MAX)
            } else if (notesDirty) {
                stringResource(R.string.assistant_governance_direction_notes_count, notesCount, AssistantGovernanceBounds.DIRECTION_NOTES_MAX)
            } else null,
            isError = notesOver,
            enabled = !saving && !notesState.loading,
            minLines = 3,
            maxLines = 6,
            autofill = false,
            readingContent = true,
        )
        if (!notesState.error.isNullOrBlank()) {
            Spacer(Modifier.height(Tokens.Space.xs))
            JInlineStatus(
                text = notesState.error,
                tone = InlineTone.Failed,
                modifier = Modifier.testTag("conversation-notes-error"),
            )
        }
        Spacer(Modifier.height(Tokens.Space.s))
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.End,
        ) {
            JButton(
                text = stringResource(R.string.assistant_conversation_notes_save),
                onClick = onConfirm,
                modifier = Modifier.testTag("conversation-notes-save"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Small,
                enabled = !saving && !notesState.loading && (notesDirty || notesState.conflict != null) && !notesOver,
                loading = notesState.saving,
            )
        }

        Spacer(Modifier.height(Tokens.Space.m))
        JDivider()
        Spacer(Modifier.height(Tokens.Space.s))
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            if (bound) {
                JButton(
                    text = stringResource(R.string.assistant_conversation_project_remove),
                    onClick = onRemove,
                    modifier = Modifier.testTag("conversation-project-remove"),
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    enabled = !saving,
                    loading = busyTarget == "",
                )
            }
            Spacer(Modifier.weight(1f))
            JButton(
                text = stringResource(R.string.assistant_cancel),
                onClick = { if (!saving) onDismiss() },
                modifier = Modifier.testTag("conversation-project-cancel"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Medium,
                enabled = !saving,
            )
        }
    }
}

@Composable
private fun ConversationProjectChoiceRow(
    choice: ConversationProjectChoice,
    saving: Boolean,
    savingThis: Boolean,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val clickable = !saving && !choice.current
    val rowAlpha = if (saving && !savingThis && !choice.current) 0.5f else 1f
    val rowModifier = Modifier
        .fillMaxWidth()
        .heightIn(min = Tokens.MinTouch.android)
        .clip(PersonaTheme.shapes.controlShape)
        .then(if (choice.current) Modifier.background(palette.surfaceStrong) else Modifier)
        .semantics { selected = choice.current }
        .clickable(enabled = clickable, role = Role.Button, onClick = onClick)
        .stableAlpha(rowAlpha)
        .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
        .testTag("conversation-project-choice-${choice.slug}")

    Row(
        modifier = rowModifier,
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        if (savingThis) {
            JSpinner(Modifier.size(Tokens.Size.markS))
        } else {
            JIcon(
                icon = if (choice.current) PersonaIcons.done else PersonaIcons.folder,
                contentDescription = null,
                size = Tokens.Size.iconXS,
                tint = if (choice.current) palette.ink2 else palette.ink3,
                decorative = true,
            )
        }
        Text(
            text = choice.name,
            modifier = Modifier.weight(1f),
            style = PersonaTheme.type.body,
            color = palette.ink,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        if (choice.current) {
            Text(
                text = stringResource(R.string.assistant_conversation_project_current),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
                maxLines = 1,
                softWrap = false,
            )
        } else if (choice.suggested) {
            Box(
                modifier = Modifier
                    .clip(PersonaTheme.shapes.chipShape)
                    .background(palette.accentSoft)
                    .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xxs),
            ) {
                Text(
                    text = stringResource(R.string.assistant_conversation_project_suggested),
                    style = PersonaTheme.type.micro,
                    fontWeight = FontWeight.Medium,
                    color = palette.accent,
                    maxLines = 1,
                    softWrap = false,
                )
            }
        }
    }
}
