package persona.core.designsystem

import androidx.compose.ui.res.stringResource
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.ModelNames
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.modelName
import persona.core.designsystem.icons.PhIcons
import persona.core.domain.models.ModelVariantGroups

/** The synthetic catalog entry that stands for following the launcher's own default (e.g. Claude Code's `default`). */
const val LauncherDefaultModelId = "default"

/** The model a launcher runs when none is given: prefers a concrete default or a resolved placeholder. */
fun List<AgentModel>.defaultCatalogModel(): AgentModel? =
    firstOrNull { it.isDefault && (it.id != LauncherDefaultModelId || !it.resolved.isNullOrBlank()) }
        ?: firstOrNull { it.isDefault }

/**
 * A launcher's /model list to pick from (#794, #943): the follow-default row first, then every concrete model the agent
 * offers (including its current default, annotated with a badge so users can pin it explicitly without drifting when
 * defaults change), searchable by name, id, folded aliases, resolved model and description. Picking one closes it;
 * "Refresh" asks the CLI again. [custom] also takes an id the list does not have (model configuration): the one in use
 * stays shown, and what is typed can be used as is.
 */
@Composable
fun JModelSheet(
    note: String,
    models: List<AgentModel>,
    selected: String,
    defaultDetail: String?,
    loading: Boolean,
    error: String?,
    onPick: (String) -> Unit,
    onRefresh: () -> Unit,
    onDismiss: () -> Unit,
    initialQuery: String = "",
    custom: Boolean = false,
    /** The launcher's display name, repeated on every model row when this sheet is a start's picker. */
    owner: String? = null,
    /** A per-session pick can describe how the ID is used. Model settings describes saving it. */
    customDetail: String? = null,
    acceptsCustomId: (String) -> Boolean = { true },
    suggestCustomId: ((String) -> String?)? = null,
    /** Context-specific label for the follow-default row (`""` selection). */
    defaultLabel: String = stringResource(R.string.designsystem_modelpanel_default_row),
    /** Fold sibling thinking-effort variants into a single base model row when paired with an effort selector. */
    foldVariants: Boolean = false,
) {
    val res = LocalResources.current
    var query by remember { mutableStateOf(initialQuery) }
    val catalog = remember(models, foldVariants) {
        if (foldVariants) ModelVariantGroups.foldLauncherModels(models) else models
    }
    val shown = remember(catalog, query) {
        catalog.filter { it.id != LauncherDefaultModelId && it.matches(query) }.distinctBy { it.id }
    }
    val unlisted = selected.takeIf { custom && it.isNotEmpty() && ModelVariantGroups.exactModelMatch(catalog, it) == null }
    val typed = if (custom) customModelId(catalog, query)?.takeIf(acceptsCustomId) else null
    val trimmedQuery = query.trim()
    val invalidCustomId = custom && trimmedQuery.isNotEmpty() && !acceptsCustomId(trimmedQuery)
    val suggestion = if (invalidCustomId) suggestCustomId?.invoke(query) else null
    val currentDefaultBadge = stringResource(R.string.designsystem_model_current_default)
    // Results start from the top: the list would otherwise keep the row it was at, and "Default" coming back in front of it
    // once the query is cleared would stay above the viewport.
    val scroll = rememberLazyListState()
    LaunchedEffect(query) { scroll.scrollToItem(0) }
    JSheet(onDismiss = onDismiss, title = stringResource(R.string.designsystem_model_title)) {
        Text(note, style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
        Spacer(Modifier.height(Tokens.Space.m))
        JSearchField(query, { query = it }, stringResource(if (custom) R.string.designsystem_model_search_custom else R.string.designsystem_model_search))
        Spacer(Modifier.height(Tokens.Space.m))
        LazyColumn(Modifier.fillMaxWidth().weight(1f), scroll, contentPadding = PaddingValues(bottom = Tokens.Space.l)) {
            error?.let { item("error") { JInlineStatus(stringResource(R.string.designsystem_model_refresh_failed, it), tone = InlineTone.Failed) } }
            if (query.isBlank()) item("default") {
                val rows = if (unlisted != null) 2 else 1
                Column {
                    JGroupItem(GroupPosition.of(0, rows)) {
                        ModelChoice(
                            title = defaultLabel,
                            detail = defaultDetail,
                            description = null,
                            selected = selected.isEmpty(),
                            owner = owner,
                            modifier = Modifier.testTag("modelSheet.row.default"),
                        ) { onPick(""); onDismiss() }
                    }
                    if (unlisted != null) JGroupItem(GroupPosition.of(1, rows)) {
                        ModelChoice(
                            title = modelName(unlisted),
                            detail = stringResource(R.string.designsystem_model_unlisted),
                            description = null,
                            selected = true,
                            owner = owner,
                            modifier = Modifier.testTag("modelSheet.row.unlisted"),
                        ) { onDismiss() }
                    }
                }
            }
            item("all") {
                JSectionHeader(stringResource(if (query.isBlank()) R.string.designsystem_model_all else R.string.designsystem_model_results), count = shown.size, action = {
                    if (loading) JSpinner() else JTextButton(stringResource(R.string.designsystem_model_refresh), onRefresh, icon = PhIcons.ArrowsClockwise)
                })
            }
            if (shown.isEmpty() && typed == null) {
                if (invalidCustomId) {
                    item("invalid-id") {
                        JInlineStatus(
                            stringResource(R.string.designsystem_model_invalid_id),
                            Modifier.padding(top = Tokens.Space.s),
                            tone = InlineTone.Failed,
                        )
                    }
                    suggestion?.let { id ->
                        item("suggestion") {
                            JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.s)) {
                                ModelChoice(
                                    title = stringResource(R.string.designsystem_model_use, id),
                                    detail = stringResource(R.string.designsystem_model_suggestion_detail),
                                    description = null,
                                    selected = id == selected,
                                    owner = owner,
                                ) { onPick(id); onDismiss() }
                            }
                        }
                    }
                } else item("none") {
                    JEmptyState(stringResource(R.string.designsystem_model_none), stringResource(R.string.designsystem_model_none_detail), icon = PhIcons.MagnifyingGlass)
                }
            }
            itemsIndexed(shown, key = { _, model -> model.id }) { index, model ->
                val folded = ModelVariantGroups.isFoldedLauncherModel(model)
                val isSelected = selected.isNotEmpty() && (
                    model.id.equals(selected, ignoreCase = true) ||
                        model.aliases.any { it.equals(selected, ignoreCase = true) } ||
                        (folded && model.resolved.equals(selected, ignoreCase = true))
                    )
                val badge = if (model.isDefault && !model.custom) currentDefaultBadge else null
                val rowDesc = ModelCopy.rowDescription(
                    id = model.id,
                    name = model.name,
                    description = model.description,
                    contextSize = ModelNames.contextSize(model.id).ifEmpty { ModelNames.withoutContextQualifier(model.name).second },
                    efforts = model.selectableEfforts,
                    providerDefault = false,
                    runs = null,
                    runsFromSettings = false,
                    effortLabel = { it.replaceFirstChar(Char::uppercaseChar) },
                    res = res,
                )
                val rowModelId = if (folded) {
                    if (isSelected) selected else (model.resolved ?: model.id)
                } else {
                    model.detailLine() ?: model.id
                }
                JGroupItem(GroupPosition.of(index, shown.size)) {
                    ModelChoice(
                        title = ModelCopy.localizeModelName(model.label, model.id, res),
                        detail = if (folded) null else model.detailLine(),
                        description = rowDesc,
                        modelId = rowModelId,
                        selected = isSelected,
                        owner = owner,
                        badge = badge,
                        modifier = Modifier.testTag("modelSheet.row.${if (folded) model.resolved ?: model.id else model.id}"),
                    ) { onPick(model.id); onDismiss() }
                }
            }
            typed?.let { id ->
                item("custom") {
                    JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.m)) {
                        ModelChoice(
                            title = stringResource(R.string.designsystem_model_use, id),
                            detail = customDetail ?: stringResource(R.string.designsystem_model_use_detail),
                            description = null,
                            selected = id == selected,
                            owner = owner,
                        ) { onPick(id); onDismiss() }
                    }
                }
            }
        }
    }
}

@Composable
private fun ModelChoice(
    title: String,
    detail: String?,
    description: String?,
    selected: Boolean,
    owner: String? = null,
    badge: String? = null,
    modelId: String? = null,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
) {
    if (modelId == null) {
        JRow(
            title,
            modifier = modifier.semantics { this.selected = selected },
            subtitle = listOfNotNull(launcherModelRowDetail(owner, detail), description?.takeIf { it.isNotBlank() }).joinToString("\n").ifEmpty { null },
            subtitleLines = 3,
            chevron = false,
            titleAccessory = badge?.let { label ->
                { JTag(label, Modifier.testTag("modelSheet.currentDefault")) }
            },
            onClick = onClick,
            trailing = if (selected) ({ JIcon(PhIcons.Check, stringResource(R.string.designsystem_selected), tint = PersonaTheme.palette.ink) }) else null,
        )
        return
    }
    val palette = PersonaTheme.palette
    val descLine = listOfNotNull(owner?.trim()?.takeIf(String::isNotEmpty), description?.takeIf(String::isNotBlank)).joinToString(" · ")
    Row(
        modifier = modifier
            .fillMaxWidth()
            .clickable(role = Role.Button, onClick = onClick)
            .semantics { this.selected = selected }
            .padding(horizontal = rowPadding, vertical = Tokens.Space.m),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(title, style = PersonaTheme.type.body, color = palette.ink, maxLines = 2, overflow = TextOverflow.Ellipsis)
                badge?.let { JTag(it, Modifier.testTag("modelSheet.currentDefault")) }
            }
            if (descLine.isNotEmpty()) {
                Text(descLine, style = PersonaTheme.type.caption, color = palette.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            Text(modelId, style = PersonaTheme.type.codeSmall, color = palette.ink3, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (selected) {
            JIcon(PhIcons.Check, stringResource(R.string.designsystem_selected), tint = palette.ink)
        }
    }
}

/** A model row keeps its launcher's name beside the model detail, never instead of it. */
internal fun launcherModelRowDetail(owner: String?, detail: String?): String? =
    listOfNotNull(owner?.trim()?.takeIf(String::isNotEmpty), detail?.trim()?.takeIf(String::isNotEmpty)).joinToString(" · ").ifEmpty { null }

/** A model's second line: its id when the name is another word for it, and the model an alias stands for. */
fun AgentModel.detailLine(): String? {
    val rawLabel = name.ifBlank { id }
    val id = id.takeUnless { it.equals(rawLabel, ignoreCase = true) }
    val resolved = resolved?.takeIf { it.isNotBlank() && !it.equals(rawLabel, true) && it != this.id }
    return when {
        id != null && resolved != null -> "$id → $resolved"
        else -> id ?: resolved
    }
}

/** Whether [query] is in the model's name, friendly label, id, folded aliases, resolved model or description. */
fun AgentModel.matches(query: String): Boolean {
    val q = query.trim()
    return q.isEmpty() || (listOf(name, label, id, resolved.orEmpty(), description.orEmpty()) + aliases).any { it.contains(q, ignoreCase = true) }
}

/** What is typed in the search, as an id to use when no model has exactly that id (or alias); null when it is no id (blank, words). */
fun customModelId(models: List<AgentModel>, query: String): String? {
    val id = query.trim()
    return id.takeIf { it.isNotEmpty() && it.none(Char::isWhitespace) && ModelVariantGroups.exactModelMatch(models, it) == null }
}
