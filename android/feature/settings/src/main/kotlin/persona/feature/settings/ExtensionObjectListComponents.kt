package persona.feature.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.ExtensionField
import persona.core.contracts.api.ExtensionSecret
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JDivider
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JRow
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

/** Sibling-field context for a form field (top-level form, object group, or object-list row). */
internal data class ExtensionFieldScope(
    val scopeFields: List<ExtensionField>,
    val listField: ExtensionField? = null,
)

/** Active bottom-sheet picker request for an extension form field. */
internal sealed interface ExtensionFieldSheetRequest {
    data class Choice(val field: ExtensionField, val path: List<String>, val scope: ExtensionFieldScope) : ExtensionFieldSheetRequest
    data class Model(val field: ExtensionField, val path: List<String>, val scope: ExtensionFieldScope) : ExtensionFieldSheetRequest
    data class Effort(val field: ExtensionField, val path: List<String>, val scope: ExtensionFieldScope) : ExtensionFieldSheetRequest
}

/** Ensures every unique `(launcher, machine)` catalog referenced by `format: "model"` fields is fetched once. */
@Composable
internal fun ExtensionModelCatalogEffect(detail: ExtensionDetail?, draft: JsonObject, model: ExtensionModel) {
    val fields = detail?.form.orEmpty()
    val refs = remember(fields, draft) { ExtensionModelFields.referencedModelCatalogs(fields, draft) }
    val signature = remember(refs) { refs.joinToString("\n") { it.key } }
    LaunchedEffect(model, signature) {
        if (refs.isEmpty()) return@LaunchedEffect
        coroutineScope {
            for (ref in refs) {
                launch { model.ensureModelCatalog(ref.launcher, ref.machine) }
            }
        }
    }
}

/**
 * Plain structured object list (`object_lists=1`, #26266 / #26304): one card per item without per-entry secrets or
 * secret-deletion confirmation. Preserves explicit `[]` when the field declares non-empty defaults and offers Restore defaults.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ExtensionObjectListField(
    field: ExtensionField,
    title: String,
    path: List<String>,
    state: ExtensionState,
    model: ExtensionModel,
    lists: FormLists,
    enabled: Boolean,
    onOpenSheet: (ExtensionFieldSheetRequest) -> Unit,
    onSecret: (ExtensionSecret, String) -> Unit,
    secretsAvailable: Boolean,
) {
    val res = LocalResources.current
    val entries = ExtensionDraft.objectListItems(state.draft, path, field)
    val itemFields = field.items?.fields.orEmpty()
    val maxItems = field.maxItems ?: ExtensionModel.DEFAULT_MAX_OBJECT_ITEMS
    val minItems = field.minItems ?: 0
    val canRemove = enabled && !(field.required == true && entries.size <= minItems)
    val isClearedToEmpty = field.hasNonEmptyDefaultList && state.value(path) is JsonArray && entries.isEmpty()
    val rowState = remember(state, path, entries) {
        if (state.value(path) is JsonArray) state
        else state.copy(draft = ExtensionDraft.set(state.draft, path, JsonArray(entries)))
    }
    val rowScope = remember(itemFields, field) { ExtensionFieldScope(scopeFields = itemFields, listField = field) }

    Text(title, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2, maxLines = 2)
    Column(
        Modifier.fillMaxWidth().testTag("object-list-${field.name}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        entries.forEachIndexed { index, entry ->
            val rowKey = state.entryKeyFor(field.name, index, entry)
            key(rowKey) {
                val entryTitle = ExtensionText.objectEntryTitle(res, field, entry, index)
                val summary = ExtensionText.objectEntrySummary(res, entry)
                JCard(Modifier.fillMaxWidth().testTag("object-entry-$index"), padding = Tokens.Space.m) {
                    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        Row(
                            Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                                Text(
                                    entryTitle,
                                    style = PersonaTheme.type.bodyStrong,
                                    color = PersonaTheme.palette.ink,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                summary?.let { line ->
                                    Text(
                                        line,
                                        style = PersonaTheme.type.caption,
                                        color = PersonaTheme.palette.ink3,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                            JIconButton(
                                PersonaIcons.close,
                                stringResource(R.string.settings_ext_entry_remove, entryTitle),
                                onClick = { model.removeObjectListItemByKey(field.name, rowKey) },
                                enabled = canRemove,
                                raised = false,
                            )
                        }
                        JDivider()
                        itemFields.forEach { subField ->
                            ExtensionFieldBlock(
                                field = subField,
                                path = path + listOf(index.toString(), subField.name),
                                state = rowState,
                                model = model,
                                lists = lists,
                                scope = rowScope,
                                onOpenSheet = onOpenSheet,
                                onSecret = onSecret,
                                secretsAvailable = secretsAvailable,
                                topPadding = Tokens.Space.xs,
                            )
                        }
                    }
                }
            }
        }
        FlowRow(
            Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JButton(
                stringResource(R.string.settings_ext_entry_add),
                onClick = { model.addObjectListItem(field.name) },
                kind = JButtonKind.Secondary,
                size = JButtonSize.Medium,
                icon = PersonaIcons.add,
                enabled = enabled && entries.size < maxItems,
            )
            if (isClearedToEmpty) {
                JButton(
                    stringResource(R.string.settings_ext_list_restore_defaults),
                    onClick = { model.restoreObjectListDefaults(field.name) },
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    enabled = enabled,
                )
            }
        }
    }
}

/**
 * Linked model field (`format: "model"`, #26266 / #26304): resolves sibling launcher (and optional machine), enforces
 * `fixed` vs `passthrough` policy, preserves saved unlisted values with an inline warning, and falls back to plain text
 * when no catalog is available or no launcher is bound.
 */
@Composable
internal fun ExtensionModelFieldControl(
    field: ExtensionField,
    title: String,
    description: String?,
    error: String?,
    path: List<String>,
    state: ExtensionState,
    model: ExtensionModel,
    lists: FormLists,
    scope: ExtensionFieldScope,
    enabled: Boolean,
    onOpenSheet: (ExtensionFieldSheetRequest) -> Unit,
) {
    val res = LocalResources.current
    val current = (state.value(path) as? JsonPrimitive)?.contentOrNull.orEmpty()
    val launcher = ExtensionModelFields.siblingStringValue(state.draft, path, field.launcherField, scope.scopeFields)
    val machine = ExtensionModelFields.siblingStringValue(state.draft, path, field.machineField, scope.scopeFields)
    val entry = launcher.takeIf { it.isNotEmpty() }?.let { state.modelCatalogs[ExtensionModelFields.modelCatalogKey(it, machine)] }
    val eval = ExtensionModelFields.modelFieldState(res, launcher, current, lists.launchers, entry)
    val fieldTag = ExtensionDraft.fieldPath(path)

    if (launcher.isEmpty()) {
        if (current.isNotEmpty()) {
            JTextField(
                value = current,
                onValueChange = { model.editModel(path, it, scope.scopeFields, scope.listField) },
                modifier = Modifier.fillMaxWidth().testTag("model-text-$fieldTag"),
                label = title,
                placeholder = stringResource(R.string.settings_ext_model_use_launcher_default),
                supportingText = error ?: description,
                singleLine = true,
                enabled = enabled,
                isError = error != null,
                keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.None, keyboardType = KeyboardType.Text),
            )
        } else {
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title,
                    subtitle = description,
                    value = stringResource(R.string.settings_ext_model_pick_launcher_first),
                    enabled = false,
                )
            }
            error?.let { ExtensionFieldInlineError(it) }
        }
        eval.warning?.let { warning ->
            JInlineStatus(warning, Modifier.testTag("field-warning-$fieldTag"), tone = InlineTone.Caution, maxLines = 4)
        }
        return
    }

    val usePickerRow = eval.choices.isNotEmpty() || eval.policy == ExtensionModelPolicy.Fixed || entry?.loading == true
    if (usePickerRow) {
        val valueLabel = when {
            entry?.loading == true && eval.choices.isEmpty() && current.isEmpty() ->
                stringResource(R.string.settings_ext_model_loading)
            current.isEmpty() -> stringResource(R.string.settings_ext_model_use_launcher_default)
            eval.matched != null -> ExtensionModelFields.formatModelChoiceLabel(eval.matched)
            eval.policy == ExtensionModelPolicy.Fixed -> stringResource(R.string.settings_ext_model_unavailable_option, current)
            else -> current
        }
        val canTap = enabled && !(entry?.loading == true && eval.choices.isEmpty() && eval.policy != ExtensionModelPolicy.Fixed)
        JGroupItem(GroupPosition.Single) {
            JRow(
                title,
                modifier = Modifier.testTag("model-picker-$fieldTag"),
                subtitle = description,
                value = valueLabel,
                enabled = canTap,
                onClick = { onOpenSheet(ExtensionFieldSheetRequest.Model(field, path, scope)) },
            )
        }
        if (entry?.loading == true) {
            Text(stringResource(R.string.settings_ext_model_loading), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3)
        }
        error?.let { ExtensionFieldInlineError(it) }
    } else {
        JTextField(
            value = current,
            onValueChange = { model.editModel(path, it, scope.scopeFields, scope.listField) },
            modifier = Modifier.fillMaxWidth().testTag("model-text-$fieldTag"),
            label = title,
            placeholder = stringResource(R.string.settings_ext_model_use_launcher_default),
            supportingText = error ?: description,
            singleLine = true,
            enabled = enabled,
            isError = error != null,
            keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.None, keyboardType = KeyboardType.Text),
        )
    }
    eval.warning?.let { warning ->
        JInlineStatus(warning, Modifier.testTag("field-warning-$fieldTag"), tone = InlineTone.Caution, maxLines = 4)
    }
}

/**
 * Linked reasoning effort field (`format: "effort"`, #26266 / #26304): resolves sibling `format: "model"` field and
 * offers only the levels supported by that model, with text fallback when talking to an older hub without a catalog.
 */
@Composable
internal fun ExtensionEffortFieldControl(
    field: ExtensionField,
    title: String,
    description: String?,
    error: String?,
    path: List<String>,
    state: ExtensionState,
    model: ExtensionModel,
    scope: ExtensionFieldScope,
    enabled: Boolean,
    onOpenSheet: (ExtensionFieldSheetRequest) -> Unit,
) {
    val res = LocalResources.current
    val current = (state.value(path) as? JsonPrimitive)?.contentOrNull.orEmpty()
    val modelField = scope.scopeFields.firstOrNull { it.name == field.modelField }
    val selectedModel = ExtensionModelFields.siblingStringValue(state.draft, path, field.modelField, scope.scopeFields)
    val launcher = ExtensionModelFields.siblingStringValue(state.draft, path, modelField?.launcherField, scope.scopeFields)
    val machine = ExtensionModelFields.siblingStringValue(state.draft, path, modelField?.machineField, scope.scopeFields)
    val entry = launcher.takeIf { it.isNotEmpty() }?.let { state.modelCatalogs[ExtensionModelFields.modelCatalogKey(it, machine)] }
    val eval = ExtensionModelFields.effortFieldState(res, launcher, selectedModel, current, entry)
    val fieldTag = ExtensionDraft.fieldPath(path)

    val textFallback = launcher.isNotEmpty() && entry != null && !entry.loading && entry.catalog == null
    if (textFallback) {
        JTextField(
            value = current,
            onValueChange = { model.edit(path, it.takeIf(String::isNotEmpty)?.let(::JsonPrimitive)) },
            modifier = Modifier.fillMaxWidth().testTag("effort-text-$fieldTag"),
            label = title,
            placeholder = stringResource(R.string.settings_ext_effort_row_default),
            supportingText = error ?: description,
            singleLine = true,
            enabled = enabled,
            isError = error != null,
            keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.None, keyboardType = KeyboardType.Text),
        )
        return
    }

    val defaultRowLabel = eval.defaultEffort?.takeIf { it.isNotBlank() }?.let {
        stringResource(R.string.settings_ext_effort_row_default_named, effortDisplayLabel(res, it))
    } ?: stringResource(R.string.settings_ext_effort_row_default)
    val unsupportedSaved = current.isNotEmpty() && (
        (eval.knownModel && eval.supported.isEmpty()) ||
            (eval.supported.isNotEmpty() && current !in eval.supported)
        )
    val valueLabel = when {
        current.isEmpty() -> defaultRowLabel
        unsupportedSaved -> stringResource(R.string.settings_ext_effort_unsupported_option, effortDisplayLabel(res, current))
        else -> effortDisplayLabel(res, current)
    }
    val rowEnabled = enabled && launcher.isNotEmpty() && (eval.supported.isNotEmpty() || current.isNotEmpty())
    JGroupItem(GroupPosition.Single) {
        JRow(
            title,
            modifier = Modifier.testTag("effort-picker-$fieldTag"),
            subtitle = description,
            value = valueLabel,
            enabled = rowEnabled,
            onClick = { onOpenSheet(ExtensionFieldSheetRequest.Effort(field, path, scope)) },
        )
    }
    if (current.isEmpty() && eval.knownModel && eval.supported.isEmpty()) {
        Text(stringResource(R.string.settings_ext_effort_model_no_levels), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3)
    }
    eval.warning?.let { warning ->
        JInlineStatus(warning, Modifier.testTag("field-warning-$fieldTag"), tone = InlineTone.Caution, maxLines = 4)
    }
    error?.let { ExtensionFieldInlineError(it) }
}

@Composable
private fun ExtensionFieldInlineError(text: String) {
    Text(text, style = PersonaTheme.type.caption, color = PersonaTheme.palette.danger.text)
}

/** Renders the active choice, model, or effort picker sheet for an extension form field. */
@Composable
internal fun ExtensionFieldSheets(
    request: ExtensionFieldSheetRequest?,
    state: ExtensionState,
    model: ExtensionModel,
    lists: FormLists,
    onDismiss: () -> Unit,
) {
    val req = request ?: return
    val res = LocalResources.current
    when (req) {
        is ExtensionFieldSheetRequest.Choice -> {
            val rowDraft = rowDraftForSheet(state.draft, req.path, req.scope.listField)
            val current = ExtensionDraft.value(rowDraft, req.path)
            val options = ExtensionPickers.choices(res, req.field, (current as? JsonPrimitive)?.contentOrNull, lists.machines, lists.launchers)
                ?.map { JsonPrimitive(it.value) to it.label } ?: req.field.enum.orEmpty().map { it.value to it.label }
            fun select(next: JsonPrimitive?) {
                if (req.field.picksLauncher) {
                    model.editLauncher(req.path, next?.contentOrNull, req.scope.scopeFields, req.scope.listField)
                } else {
                    model.edit(req.path, next)
                }
            }
            val actions = listOf(
                JAction(ExtensionText.placeholder(res, req.field), checked = current == null, onClick = {
                    if (req.field.picksLauncher) model.editLauncher(req.path, null, req.scope.scopeFields, req.scope.listField)
                    else model.edit(req.path, null)
                }),
            ) + options.map { (value, label) ->
                JAction(label, checked = current == value, onClick = {
                    if (req.field.picksLauncher) select(value as? JsonPrimitive)
                    else model.edit(req.path, value)
                })
            }
            JActionSheet(actions, onDismiss, title = ExtensionText.fieldTitle(res, req.field), multilineActions = true)
        }
        is ExtensionFieldSheetRequest.Model -> {
            val rowDraft = rowDraftForSheet(state.draft, req.path, req.scope.listField)
            val current = (ExtensionDraft.value(rowDraft, req.path) as? JsonPrimitive)?.contentOrNull.orEmpty()
            val launcher = ExtensionModelFields.siblingStringValue(rowDraft, req.path, req.field.launcherField, req.scope.scopeFields)
            val machine = ExtensionModelFields.siblingStringValue(rowDraft, req.path, req.field.machineField, req.scope.scopeFields)
            val entry = launcher.takeIf { it.isNotEmpty() }?.let { state.modelCatalogs[ExtensionModelFields.modelCatalogKey(it, machine)] }
            val eval = ExtensionModelFields.modelFieldState(res, launcher, current, lists.launchers, entry)
            val sheetTitle = ExtensionText.fieldTitle(res, req.field)
            if (eval.policy == ExtensionModelPolicy.Fixed) {
                val actions = buildList {
                    add(JAction(stringResource(R.string.settings_ext_model_use_launcher_default), checked = current.isEmpty()) {
                        model.editModel(req.path, null, req.scope.scopeFields, req.scope.listField)
                    })
                    if (current.isNotEmpty() && eval.matched == null) {
                        add(JAction(stringResource(R.string.settings_ext_model_unavailable_option, current), checked = true) {})
                    }
                    for (choice in eval.choices) {
                        add(JAction(choice.label, checked = eval.matched?.id == choice.id) {
                            model.editModel(req.path, choice.id, req.scope.scopeFields, req.scope.listField)
                        })
                    }
                }
                JActionSheet(actions, onDismiss, title = sheetTitle, multilineActions = true)
            } else {
                ExtensionPassthroughModelSheet(
                    title = sheetTitle,
                    current = current,
                    matchedId = eval.matched?.id,
                    choices = eval.choices,
                    onSelect = { next ->
                        model.editModel(req.path, next, req.scope.scopeFields, req.scope.listField)
                        onDismiss()
                    },
                    onDismiss = onDismiss,
                )
            }
        }
        is ExtensionFieldSheetRequest.Effort -> {
            val rowDraft = rowDraftForSheet(state.draft, req.path, req.scope.listField)
            val current = (ExtensionDraft.value(rowDraft, req.path) as? JsonPrimitive)?.contentOrNull.orEmpty()
            val modelField = req.scope.scopeFields.firstOrNull { it.name == req.field.modelField }
            val selectedModel = ExtensionModelFields.siblingStringValue(rowDraft, req.path, req.field.modelField, req.scope.scopeFields)
            val launcher = ExtensionModelFields.siblingStringValue(rowDraft, req.path, modelField?.launcherField, req.scope.scopeFields)
            val machine = ExtensionModelFields.siblingStringValue(rowDraft, req.path, modelField?.machineField, req.scope.scopeFields)
            val entry = launcher.takeIf { it.isNotEmpty() }?.let { state.modelCatalogs[ExtensionModelFields.modelCatalogKey(it, machine)] }
            val eval = ExtensionModelFields.effortFieldState(res, launcher, selectedModel, current, entry)
            val defaultLabel = eval.defaultEffort?.takeIf { it.isNotBlank() }?.let {
                stringResource(R.string.settings_ext_effort_default_named, effortDisplayLabel(res, it))
            } ?: stringResource(R.string.settings_ext_effort_use_default)
            val actions = buildList {
                add(JAction(defaultLabel, checked = current.isEmpty()) { model.edit(req.path, null) })
                if (current.isNotEmpty() && current !in eval.supported) {
                    add(JAction(stringResource(R.string.settings_ext_effort_unsupported_option, effortDisplayLabel(res, current)), checked = true) {})
                }
                for (level in eval.supported) {
                    add(JAction(effortDisplayLabel(res, level), checked = current == level) {
                        model.edit(req.path, JsonPrimitive(level))
                    })
                }
            }
            JActionSheet(actions, onDismiss, title = ExtensionText.fieldTitle(res, req.field), multilineActions = true)
        }
    }
}

@Composable
private fun ExtensionPassthroughModelSheet(
    title: String,
    current: String,
    matchedId: String?,
    choices: List<ModelChoiceOption>,
    onSelect: (String?) -> Unit,
    onDismiss: () -> Unit,
) {
    var customInput by remember(current, matchedId) {
        mutableStateOf(if (current.isNotEmpty() && matchedId == null) current else "")
    }
    JSheet(onDismiss, title = title) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(vertical = Tokens.Space.s),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            val totalRows = 1 + choices.size
            Column(Modifier.fillMaxWidth()) {
                JGroupItem(GroupPosition.of(0, totalRows)) {
                    JRow(
                        stringResource(R.string.settings_ext_model_use_launcher_default),
                        titleLines = 2,
                        chevron = false,
                        trailing = if (current.isEmpty()) ({ JIcon(PersonaIcons.done, null, tint = PersonaTheme.palette.ink) }) else null,
                        onClick = { onSelect(null) },
                    )
                }
                choices.forEachIndexed { index, choice ->
                    val selected = matchedId == choice.id
                    JGroupItem(GroupPosition.of(index + 1, totalRows)) {
                        JRow(
                            choice.label,
                            titleLines = 2,
                            chevron = false,
                            trailing = if (selected) ({ JIcon(PersonaIcons.done, null, tint = PersonaTheme.palette.ink) }) else null,
                            onClick = { onSelect(choice.id) },
                        )
                    }
                }
            }
            JDivider()
            JTextField(
                value = customInput,
                onValueChange = { customInput = it },
                modifier = Modifier.fillMaxWidth().testTag("model-custom-input"),
                label = stringResource(R.string.settings_ext_model_custom_option),
                placeholder = stringResource(R.string.settings_ext_model_custom_placeholder),
                singleLine = true,
                keyboardOptions = KeyboardOptions(
                    capitalization = KeyboardCapitalization.None,
                    keyboardType = KeyboardType.Text,
                    imeAction = ImeAction.Done,
                ),
                keyboardActions = KeyboardActions(onDone = {
                    val trimmed = customInput.trim()
                    if (trimmed.isNotEmpty()) onSelect(trimmed)
                }),
            )
            JButton(
                stringResource(R.string.settings_ext_model_use_custom),
                onClick = {
                    val trimmed = customInput.trim()
                    if (trimmed.isNotEmpty()) onSelect(trimmed)
                },
                modifier = Modifier.fillMaxWidth(),
                kind = JButtonKind.Primary,
                enabled = customInput.trim().isNotEmpty(),
            )
        }
    }
}

private fun rowDraftForSheet(draft: JsonObject, path: List<String>, listField: ExtensionField?): JsonObject {
    if (listField == null || path.size < 3) return draft
    val listPath = listOf(path.first())
    if (ExtensionDraft.value(draft, listPath) is JsonArray) return draft
    return ExtensionDraft.set(draft, listPath, JsonArray(ExtensionDraft.objectListItems(draft, listPath, listField)))
}
