package persona.module.knowledge

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import persona.core.contracts.api.KnowledgeDetail
import persona.core.contracts.api.KnowledgeEntry
import persona.core.contracts.api.KnowledgeUpdate
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import kotlin.math.roundToInt

/**
 * State of the background knowledge-point topic curation toggle (`kb_topics` on `GET` / `PUT /api/v1/assistant`,
 * aligned with `web/src/views/settings/KnowledgeTopics.tsx`).
 */
internal data class TopicsCurationState(
    /** False when the repository does not implement topic curation endpoints. */
    val supported: Boolean = true,
    val loaded: Boolean = false,
    /** Null until read from the hub; defaults to on while loading. */
    val enabled: Boolean? = null,
    val busy: Boolean = false,
    val loadError: UiText? = null,
    val saveError: UiText? = null,
)

/** Topic metadata extracted from `KnowledgeDetail.meta` (`server/internal/kb/topics.go`). */
internal data class TopicMeta(
    val aliases: List<String> = emptyList(),
    val dirty: Boolean = false,
    val note: String? = null,
)

internal val KnowledgeDetail.topicMeta: TopicMeta
    get() = TopicMeta(
        aliases = meta.strings("aliases"),
        dirty = (meta?.get("dirty") as? JsonPrimitive)?.booleanOrNull == true,
        note = meta.string("note").takeIf { it.isNotBlank() },
    )

/** Parses comma-, semicolon-, or newline-separated topic aliases, preserving order and dropping blanks/duplicates. */
internal fun parseTopicAliases(raw: String): List<String> =
    raw.split(Regex("[,\uFF0C;\uFF1B\n]+"))
        .map { it.trim() }
        .filter { it.isNotEmpty() }
        .distinct()

/**
 * Editable curation fields of a topic (`PUT /api/v1/kb/topics/{id}`, `server/internal/kb/fields.go`):
 * name, one-line note, aliases (add/remove diff), importance, relevance, and tags.
 */
internal data class TopicCurationForm(
    val name: String,
    val note: String,
    val aliases: String,
    val importance: String,
    val relevance: Int,
    val tags: String,
) {
    val canSave: Boolean get() = name.trim().isNotEmpty()

    /** Builds a minimal `KnowledgeUpdate` carrying only changed topic metadata plus the tagging fields. */
    fun toUpdate(initial: TopicCurationForm): KnowledgeUpdate {
        val nextName = name.trim()
        val prevName = initial.name.trim()
        val nextNote = note.trim()
        val prevNote = initial.note.trim()
        val prevAliases = parseTopicAliases(initial.aliases)
        val nextAliases = parseTopicAliases(aliases)
        val addedAliases = nextAliases.filterNot { it in prevAliases }
        val removedAliases = prevAliases.filterNot { it in nextAliases }
        return KnowledgeUpdate(
            importance = importance,
            relevance = relevance.coerceIn(0, 100),
            tags = parseTags(tags),
            name = nextName.takeIf { it.isNotEmpty() && it != prevName },
            note = nextNote.takeIf { it.isNotEmpty() && it != prevNote },
            aliases = addedAliases.takeIf { it.isNotEmpty() },
            removeAliases = removedAliases.takeIf { it.isNotEmpty() },
        )
    }

    companion object {
        fun of(entry: KnowledgeEntry, detail: KnowledgeDetail): TopicCurationForm {
            val meta = detail.topicMeta
            val tagForm = KnowledgeTagForm.of(entry)
            return TopicCurationForm(
                name = entry.name,
                note = meta.note ?: entry.oneLine.orEmpty(),
                aliases = meta.aliases.joinToString(", "),
                importance = tagForm.importance,
                relevance = tagForm.relevance,
                tags = tagForm.tags,
            )
        }
    }
}

/**
 * Curation controls shown at the top of the Topics list (`kb_topics` toggle + "Open the knowledge map"),
 * aligned with `web/src/views/settings/KnowledgeTopics.tsx`.
 */
internal fun LazyListScope.topicsCurationCard(
    state: TopicsCurationState,
    onToggle: (Boolean) -> Unit,
    onOpenMap: () -> Unit,
) {
    if (!state.supported) return
    item("topics-curation-header", contentType = "section") {
        JSectionHeader(stringResource(R.string.knowledge_ui_topics_curation_title))
    }
    item("topics-curation-switch", contentType = "row") {
        val loadErrorText = state.loadError?.let { stringResource(R.string.knowledge_ui_topics_curation_load_failed, it.text()) }
        JGroupItem(GroupPosition(first = true, last = false)) {
            JSwitchRow(
                title = stringResource(R.string.knowledge_ui_topics_curation_switch),
                checked = state.enabled ?: true,
                onCheckedChange = onToggle,
                modifier = Modifier.testTag("knowledge-topics-curation-switch"),
                subtitle = loadErrorText,
                enabled = state.enabled != null && !state.busy,
                titleLines = 2,
            )
        }
    }
    item("topics-curation-map", contentType = "row") {
        JGroupItem(GroupPosition(first = false, last = true)) {
            JRow(
                stringResource(R.string.knowledge_ui_topics_open_map),
                modifier = Modifier.testTag("knowledge-topics-open-map"),
                leadingIcon = PersonaIcons.knowledgeMap,
                onClick = onOpenMap,
            )
        }
    }
    item("topics-curation-footer", contentType = "note") {
        Text(
            stringResource(R.string.knowledge_ui_topics_curation_footer),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink3,
            modifier = Modifier.padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.s),
        )
    }
    state.saveError?.let { error ->
        item("topics-curation-error", contentType = "notice") {
            JNotice(
                stringResource(R.string.knowledge_ui_topics_curation_save_failed, error.text()),
                modifier = Modifier.padding(vertical = Tokens.Space.xs).testTag("knowledge-topics-curation-error"),
                status = Status.NeedsYou,
            )
        }
    }
}

/** Displays a topic's pending-curation status and aliases on the topic detail screen. */
@OptIn(ExperimentalLayoutApi::class)
internal fun LazyListScope.topicMetaSection(meta: TopicMeta) {
    if (meta.dirty) {
        item("topic-pending-curation", contentType = "notice") {
            JNotice(
                stringResource(R.string.knowledge_ui_topics_pending_curation),
                modifier = Modifier.padding(vertical = Tokens.Space.xs).testTag("knowledge-topic-pending"),
            )
        }
    }
    if (meta.aliases.isNotEmpty()) {
        item("topic-aliases-header", contentType = "section") {
            JSectionHeader(stringResource(R.string.knowledge_ui_topics_aliases), count = meta.aliases.size)
        }
        item("topic-aliases", contentType = "aliases") {
            JGroupItem(GroupPosition.Single) {
                FlowRow(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.m)
                        .testTag("knowledge-topic-aliases"),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    meta.aliases.forEach { alias -> JTag(alias) }
                }
            }
        }
    }
}

/**
 * Topic curation editor sheet (`PUT /api/v1/kb/topics/{id}`): edits name, one-line note, aliases, importance,
 * relevance, and tags. Manual edits stay locked over automatic background topic curation.
 */
@Composable
internal fun KnowledgeTopicEditor(
    entry: KnowledgeEntry,
    detail: KnowledgeDetail,
    tagging: KnowledgeTagging,
    onSave: (KnowledgeUpdate) -> Unit,
    onDismiss: () -> Unit,
) {
    val start = remember(entry.key, detail.meta) { TopicCurationForm.of(entry, detail) }
    var name by rememberSaveable(entry.key) { mutableStateOf(start.name) }
    var note by rememberSaveable(entry.key) { mutableStateOf(start.note) }
    var aliases by rememberSaveable(entry.key) { mutableStateOf(start.aliases) }
    var importance by rememberSaveable(entry.key) { mutableStateOf(start.importance) }
    var relevance by rememberSaveable(entry.key) { mutableIntStateOf(start.relevance) }
    var tags by rememberSaveable(entry.key) { mutableStateOf(start.tags) }
    val current = TopicCurationForm(name, note, aliases, importance, relevance, tags)
    val palette = PersonaTheme.palette
    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.knowledge_ui_topics_edit_title, entry.name),
        dismissible = !tagging.busy,
        scrollable = true,
    ) {
        Column(Modifier.fillMaxWidth().imePadding()) {
            JSectionHeader(stringResource(R.string.knowledge_ui_topics_name))
            JTextField(
                name,
                { name = it },
                modifier = Modifier.testTag("knowledge-topic-editor-name"),
                placeholder = stringResource(R.string.knowledge_ui_topics_name_placeholder),
                singleLine = true,
                enabled = !tagging.busy,
            )
            JSectionHeader(stringResource(R.string.knowledge_ui_topics_note))
            JTextField(
                note,
                { note = it },
                modifier = Modifier.testTag("knowledge-topic-editor-note"),
                placeholder = stringResource(R.string.knowledge_ui_topics_note_placeholder),
                singleLine = true,
                enabled = !tagging.busy,
            )
            JSectionHeader(stringResource(R.string.knowledge_ui_topics_aliases))
            JTextField(
                aliases,
                { aliases = it },
                modifier = Modifier.testTag("knowledge-topic-editor-aliases"),
                placeholder = stringResource(R.string.knowledge_ui_topics_aliases_placeholder),
                singleLine = true,
                enabled = !tagging.busy,
            )
            JSectionHeader(stringResource(R.string.knowledge_ui_importance))
            Row(
                Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                KnowledgeTagForm.IMPORTANCE.forEach { level ->
                    JChip(level, selected = level == importance, onClick = { if (!tagging.busy) importance = level }, status = importanceStatus(level))
                }
            }
            JSectionHeader(stringResource(R.string.knowledge_ui_relevance_value, relevance))
            JSlider(
                relevance.toFloat(),
                { relevance = it.roundToInt() },
                valueRange = 0f..100f,
                step = 5f,
                enabled = !tagging.busy,
                contentDescription = stringResource(R.string.knowledge_ui_relevance_label),
            )
            JSectionHeader(stringResource(R.string.knowledge_ui_tags))
            JTextField(
                tags,
                { tags = it },
                modifier = Modifier.testTag("knowledge-topic-editor-tags"),
                placeholder = stringResource(R.string.knowledge_ui_tags_placeholder),
                singleLine = true,
                enabled = !tagging.busy,
            )
            Spacer(Modifier.height(Tokens.Space.m))
            Text(stringResource(R.string.knowledge_ui_topics_locked_hint), style = PersonaTheme.type.caption, color = palette.ink3)
            tagging.error?.let {
                Spacer(Modifier.height(Tokens.Space.m))
                JNotice(
                    stringResource(R.string.knowledge_ui_not_saved, it.text()),
                    modifier = Modifier.testTag("knowledge-topic-editor-error"),
                    status = Status.NeedsYou,
                )
            }
            Spacer(Modifier.height(Tokens.Space.section))
            JButton(
                stringResource(R.string.knowledge_ui_save),
                { onSave(current.toUpdate(start)) },
                Modifier.fillMaxWidth().testTag("knowledge-topic-editor-save"),
                enabled = current.canSave,
                loading = tagging.busy,
                loadingText = stringResource(R.string.knowledge_ui_saving),
            )
        }
    }
}
