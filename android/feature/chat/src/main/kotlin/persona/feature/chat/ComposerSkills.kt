package persona.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import persona.core.contracts.api.SkillCatalogEntry
import persona.core.contracts.api.SkillCatalogResponse
import persona.core.designsystem.ComposerSuggestion
import persona.core.designsystem.JIcon
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.clipDrawing
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.SkillContextRef
import persona.core.domain.hasSlashSkillQuery
import persona.core.domain.rankSlashSkills

/**
 * Execution-environment skill catalog source shared by the composer's `/` palette and `@` mention panel.
 * [environmentKey] captures all execution-environment coordinates (hub, machine, cwd, manager, session, launcher, agent)
 * so cached responses never leak across environments and late responses are discarded.
 */
@Immutable
data class MentionSkills(
    val environmentKey: String,
    val load: suspend () -> SkillCatalogResponse?,
)

/** Prefer a per-conversation launcher override (PersonaModelPill) over the persisted session launcher. */
internal fun resolveSkillLauncher(conversationLauncher: String?, sessionLauncher: String?): String? =
    conversationLauncher?.trim()?.takeIf(String::isNotEmpty)
        ?: sessionLauncher?.trim()?.takeIf(String::isNotEmpty)

/** Build the cache key matching Web `useSkillCatalog` (owner/hub, machine, cwd, manager, session, launcher, agent, kind). */
internal fun skillCatalogEnvironmentKey(
    hubScope: String,
    machineId: String,
    cwd: String,
    manager: String?,
    sessionId: String?,
    launcher: String?,
    agent: String?,
    assistant: Boolean,
): String = listOf(
    hubScope,
    machineId,
    cwd,
    manager.orEmpty(),
    sessionId.orEmpty(),
    launcher.orEmpty(),
    agent.orEmpty(),
    if (assistant) "assistant" else "agent",
).joinToString("\u0000")

internal enum class SkillCatalogStatus { Loading, Partial, Error }

@Immutable
internal data class SkillCatalogUiState(
    val skills: List<SkillCatalogEntry> = emptyList(),
    val status: SkillCatalogStatus? = null,
    val unsupported: Boolean = false,
)

private data class SkillCatalogSnapshot(
    val environmentKey: String,
    val skills: List<SkillCatalogEntry>,
    val status: SkillCatalogStatus?,
    val unsupported: Boolean,
)

/**
 * Lazily reads and caches the skill catalog per execution environment, never per keystroke.
 *
 * - While [enabled] is false, issues zero requests and returns an idle state.
 * - While [enabled] is true, reuses a completed snapshot for the same [MentionSkills.environmentKey] so typing
 *   additional query characters never triggers another request.
 * - When [MentionSkills.environmentKey] changes, immediately hides the old environment's rows and drops any late
 *   response from the previous environment.
 * - An older hub returning `null` (HTTP 404/405/501) degrades silently (`unsupported = true`, `status = null`).
 * - A response whose `catalog_version != 1` is treated as unavailable (`Error`), never listed or crashed.
 */
@Composable
internal fun rememberSkillCatalogState(
    source: MentionSkills?,
    enabled: Boolean,
): SkillCatalogUiState {
    val activeKey = source?.environmentKey
    val currentActiveKey by rememberUpdatedState(activeKey)
    var settled by remember { mutableStateOf<SkillCatalogSnapshot?>(null) }

    LaunchedEffect(source, activeKey, enabled) {
        if (!enabled || source == null || activeKey == null) return@LaunchedEffect
        val existing = settled
        if (existing != null && existing.environmentKey == activeKey) {
            if (existing.status != SkillCatalogStatus.Error) return@LaunchedEffect
            // Clear the previous failure before retrying on reopen so the UI immediately shows Loading.
            settled = null
        }
        val requestKey = activeKey
        val next = try {
            val response = source.load()
            when {
                response == null -> SkillCatalogSnapshot(
                    environmentKey = requestKey,
                    skills = emptyList(),
                    status = null,
                    unsupported = true,
                )
                !response.isSupportedVersion -> SkillCatalogSnapshot(
                    environmentKey = requestKey,
                    skills = emptyList(),
                    status = SkillCatalogStatus.Error,
                    unsupported = false,
                )
                else -> SkillCatalogSnapshot(
                    environmentKey = requestKey,
                    skills = response.skills,
                    status = if (response.complete) null else SkillCatalogStatus.Partial,
                    unsupported = false,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            SkillCatalogSnapshot(
                environmentKey = requestKey,
                skills = emptyList(),
                status = SkillCatalogStatus.Error,
                unsupported = false,
            )
        }
        if (currentActiveKey == requestKey) {
            settled = next
        }
    }

    if (!enabled || source == null || activeKey == null) return SkillCatalogUiState()
    val current = settled
    if (current != null && current.environmentKey == activeKey) {
        return SkillCatalogUiState(
            skills = current.skills,
            status = current.status,
            unsupported = current.unsupported,
        )
    }
    return SkillCatalogUiState(skills = emptyList(), status = SkillCatalogStatus.Loading)
}

internal data class ComposerAutocompleteState(
    val mention: MentionToken?,
    val mentionRows: List<MentionRow>,
    val mentionItems: List<ComposerSuggestion>,
    val emptyMention: Int?,
    val mentionSkillStatus: SkillCatalogStatus?,
    val slashSkills: List<SkillCatalogEntry>,
    val slashSkillStatus: SkillCatalogStatus?,
    val slashSkillItems: List<ComposerSuggestion>,
)

@Composable
internal fun rememberComposerAutocompleteState(
    enabled: Boolean,
    state: ChatComposerState,
    slashDraft: String,
    hasBuiltInSuggestions: Boolean,
    mentions: ComposerMentions?,
    reference: ComposerReference,
    onResetReference: () -> Unit,
    onMentionOpen: (Boolean) -> Unit,
): ComposerAutocompleteState {
    val slashQuery = SlashCommand.slashQuery(slashDraft)
    val searchingSlashSkills = enabled && mentions?.skills != null && hasSlashSkillQuery(slashQuery)
    val selection = state.value.selection
    val mention = if (enabled && mentions != null && !hasBuiltInSuggestions && !searchingSlashSkills && selection.collapsed) {
        mentionAt(state.value.text, selection.start)
    } else null
    val mentionOpen = mention != null
    LaunchedEffect(mentionOpen) {
        if (!mentionOpen) onResetReference()
        onMentionOpen(mentionOpen)
    }
    DisposableEffect(Unit) { onDispose { onMentionOpen(false) } }
    val mentionSources = remember(mentions, reference) { mentions?.forReference(reference) }
    val browsing = rememberMentionListing(mentionSources, mention?.query)
    val roles = rememberMentionRoles(mentionSources?.roles, mention?.query)
    val searchingMentionSkills = enabled && mention != null && mentionSources?.skills != null && browsing.browse == null
    val skillCatalog = rememberSkillCatalogState(
        source = if (searchingSlashSkills) mentions?.skills else mentionSources?.skills,
        enabled = searchingSlashSkills || searchingMentionSkills,
    )
    val slashSkills = remember(searchingSlashSkills, skillCatalog.skills, slashQuery) {
        if (searchingSlashSkills) rankSlashSkills(skillCatalog.skills, slashQuery.orEmpty()) else emptyList()
    }
    val mentionRows = remember(mentionSources, mention?.query, browsing.listing, roles, skillCatalog.skills) {
        if (mentionSources != null && mention != null) {
            mentionRows(mentionSources, mention.query, browsing.listing, roles.orEmpty(), skillCatalog.skills)
        } else emptyList()
    }
    val mentionSkillStatus = skillCatalog.status.takeIf { searchingMentionSkills }
    val slashSkillStatus = skillCatalog.status.takeIf { searchingSlashSkills }
    val emptyMention = mention?.takeUnless { mentionSkillStatus == SkillCatalogStatus.Loading || mentionSkillStatus == SkillCatalogStatus.Error }?.let {
        when {
            roles == null -> R.string.chat_mention_reading_roles
            browsing.reading -> R.string.chat_mention_reading_folder
            browsing.browse != null -> R.string.chat_mention_no_match_folder
            reference == ComposerReference.File -> R.string.chat_layout_no_file
            reference == ComposerReference.Session -> R.string.chat_layout_no_session
            reference == ComposerReference.Other -> R.string.chat_layout_no_other_reference
            mentionSources?.roles != null || mentionSources?.skills != null || mentionSources?.directions?.isNotEmpty() == true -> R.string.chat_mention_no_match_any
            else -> R.string.chat_mention_no_match
        }
    }
    val skillSection = stringResource(R.string.chat_mention_skills)
    val slashSkillItems = slashSkills.map { skill ->
        ComposerSuggestion(
            word = skill.name,
            detail = skillSuggestionDetail(skill),
            key = "skill:${skill.id}",
            flexible = true,
            section = skillSection,
        )
    }
    val mentionItems = composerMentionItems(mentionRows)
    return ComposerAutocompleteState(
        mention = mention,
        mentionRows = mentionRows,
        mentionItems = mentionItems,
        emptyMention = emptyMention,
        mentionSkillStatus = mentionSkillStatus,
        slashSkills = slashSkills,
        slashSkillStatus = slashSkillStatus,
        slashSkillItems = slashSkillItems,
    )
}

/** Single-line detail text for a skill row in `/` and `@` pickers: source label and short description. */
internal fun skillSuggestionDetail(skill: SkillCatalogEntry): String = listOfNotNull(
    skill.source.trim().takeIf(String::isNotEmpty),
    skill.description?.trim()?.takeIf(String::isNotEmpty),
).joinToString(" · ")

/** Quiet one-line status indicator shared by `/` and `@` skill catalogs (`loading`, `partial`, `error`). */
@Composable
internal fun SkillCatalogStatusLine(
    status: SkillCatalogStatus?,
    modifier: Modifier = Modifier,
) {
    val resId = when (status) {
        SkillCatalogStatus.Loading -> R.string.chat_skills_loading
        SkillCatalogStatus.Partial -> R.string.chat_skills_partial
        SkillCatalogStatus.Error -> R.string.chat_skills_error
        null -> return
    }
    Text(
        text = stringResource(resId),
        modifier = modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.xxs)
            .testTag("chat-skill-catalog-status"),
        style = PersonaTheme.type.caption,
        color = PersonaTheme.palette.ink2,
    )
}

/** Removable skill chips displayed above the composer input field for explicitly picked skills. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ComposerSkillChips(
    skills: List<SkillContextRef>,
    onRemove: (SkillContextRef) -> Unit,
    modifier: Modifier = Modifier,
) {
    if (skills.isEmpty()) return
    val palette = PersonaTheme.palette
    val shape = PersonaTheme.shapes.chipShape
    FlowRow(
        modifier = modifier
            .fillMaxWidth()
            .testTag("chat-composer-skill-chips"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        for (skill in skills) {
            key(skill.id) {
                val removeLabel = stringResource(R.string.chat_skill_remove, skill.title)
                Row(
                    modifier = Modifier
                        .heightIn(min = Tokens.Size.wellXS)
                        .clipDrawing(shape)
                        .background(palette.accentSoft)
                        .border(Tokens.Size.hairline, palette.line, shape)
                        .clickable(role = Role.Button, onClickLabel = removeLabel) { onRemove(skill) }
                        .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xxs)
                        .testTag("chat-skill-chip-${skill.skillRef}"),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    JIcon(PersonaIcons.ai, null, size = Tokens.Size.markS, tint = palette.accent, decorative = true)
                    Text(
                        text = skill.title,
                        modifier = Modifier.weight(1f, fill = false),
                        style = PersonaTheme.type.caption,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    JIcon(PersonaIcons.close, removeLabel, size = Tokens.Size.markXS, tint = palette.ink2)
                }
            }
        }
    }
}
