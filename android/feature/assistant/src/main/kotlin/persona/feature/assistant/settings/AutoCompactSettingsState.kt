package persona.feature.assistant.settings

import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AutoCompactBounds

/** Toggle settings in Auto-compaction & idle release (`GET` / `PUT /api/v1/assistant`). */
internal enum class AutoCompactToggleField(val defaultValue: Boolean) {
    IdleAutoCompact(AutoCompactBounds.DEFAULT_IDLE_AUTO_COMPACT),
    AgyIdleAutoCompact(AutoCompactBounds.DEFAULT_AGY_IDLE_AUTO_COMPACT);

    fun value(config: AssistantConfig): Boolean? = when (this) {
        IdleAutoCompact -> config.idleAutoCompact
        AgyIdleAutoCompact -> config.agyIdleAutoCompact
    }
}

internal enum class AutoCompactRangeKind {
    Main,
    Minutes,
    Tokens,
}

/** Integer settings in Auto-compaction & idle release, matching server validation bounds. */
internal enum class AutoCompactNumberField(
    val defaultValue: Int,
    val min: Int,
    val max: Int,
    val allowsZero: Boolean,
    val rangeKind: AutoCompactRangeKind,
    val parentToggle: AutoCompactToggleField?,
) {
    MainCompactWindow(
        defaultValue = AutoCompactBounds.DEFAULT_MAIN_COMPACT_WINDOW,
        min = AutoCompactBounds.MAIN_COMPACT_WINDOW.first,
        max = AutoCompactBounds.MAIN_COMPACT_WINDOW.last,
        allowsZero = true,
        rangeKind = AutoCompactRangeKind.Main,
        parentToggle = null,
    ),
    IdleAutoCompactMinutes(
        defaultValue = AutoCompactBounds.DEFAULT_IDLE_AUTO_COMPACT_MINUTES,
        min = AutoCompactBounds.IDLE_AUTO_COMPACT_MINUTES.first,
        max = AutoCompactBounds.IDLE_AUTO_COMPACT_MINUTES.last,
        allowsZero = false,
        rangeKind = AutoCompactRangeKind.Minutes,
        parentToggle = AutoCompactToggleField.IdleAutoCompact,
    ),
    IdleAutoCompactTokens(
        defaultValue = AutoCompactBounds.DEFAULT_IDLE_AUTO_COMPACT_TOKENS,
        min = AutoCompactBounds.IDLE_AUTO_COMPACT_TOKENS.first,
        max = AutoCompactBounds.IDLE_AUTO_COMPACT_TOKENS.last,
        allowsZero = false,
        rangeKind = AutoCompactRangeKind.Tokens,
        parentToggle = AutoCompactToggleField.IdleAutoCompact,
    ),
    AgyIdleAutoCompactMinutes(
        defaultValue = AutoCompactBounds.DEFAULT_AGY_IDLE_AUTO_COMPACT_MINUTES,
        min = AutoCompactBounds.AGY_IDLE_AUTO_COMPACT_MINUTES.first,
        max = AutoCompactBounds.AGY_IDLE_AUTO_COMPACT_MINUTES.last,
        allowsZero = false,
        rangeKind = AutoCompactRangeKind.Minutes,
        parentToggle = AutoCompactToggleField.AgyIdleAutoCompact,
    ),
    AgyIdleAutoCompactTokens(
        defaultValue = AutoCompactBounds.DEFAULT_AGY_IDLE_AUTO_COMPACT_TOKENS,
        min = AutoCompactBounds.AGY_IDLE_AUTO_COMPACT_TOKENS.first,
        max = AutoCompactBounds.AGY_IDLE_AUTO_COMPACT_TOKENS.last,
        allowsZero = false,
        rangeKind = AutoCompactRangeKind.Tokens,
        parentToggle = AutoCompactToggleField.AgyIdleAutoCompact,
    ),
    IdleReleaseMinutes(
        defaultValue = AutoCompactBounds.DEFAULT_IDLE_RELEASE_MINUTES,
        min = AutoCompactBounds.IDLE_RELEASE_MINUTES.first,
        max = AutoCompactBounds.IDLE_RELEASE_MINUTES.last,
        allowsZero = false,
        rangeKind = AutoCompactRangeKind.Minutes,
        parentToggle = null,
    );

    fun value(config: AssistantConfig): Int? = when (this) {
        MainCompactWindow -> config.mainCompactWindow
        IdleAutoCompactMinutes -> config.idleAutoCompactMinutes
        IdleAutoCompactTokens -> config.idleAutoCompactTokens
        AgyIdleAutoCompactMinutes -> config.agyIdleAutoCompactMinutes
        AgyIdleAutoCompactTokens -> config.agyIdleAutoCompactTokens
        IdleReleaseMinutes -> config.idleReleaseMinutes
    }

    fun isValid(value: Int): Boolean = when (this) {
        MainCompactWindow -> AutoCompactBounds.isValidMainCompactWindow(value)
        IdleAutoCompactMinutes -> AutoCompactBounds.isValidIdleMinutes(value)
        IdleAutoCompactTokens -> AutoCompactBounds.isValidIdleTokens(value)
        AgyIdleAutoCompactMinutes -> AutoCompactBounds.isValidAgyIdleMinutes(value)
        AgyIdleAutoCompactTokens -> AutoCompactBounds.isValidAgyIdleTokens(value)
        IdleReleaseMinutes -> AutoCompactBounds.isValidIdleReleaseMinutes(value)
    }
}

/** Unsaved user edits on the Auto-compaction & idle release form. */
internal data class AutoCompactDraft(
    val toggles: Map<AutoCompactToggleField, Boolean> = emptyMap(),
    val numbers: Map<AutoCompactNumberField, String> = emptyMap(),
) {
    fun withToggle(field: AutoCompactToggleField, value: Boolean): AutoCompactDraft =
        copy(toggles = toggles + (field to value))

    fun withNumber(field: AutoCompactNumberField, value: String): AutoCompactDraft =
        copy(numbers = numbers + (field to value))
}

/** Sparse validated patch containing only fields whose effective values changed. */
internal data class AutoCompactPatch(
    val toggles: Map<AutoCompactToggleField, Boolean> = emptyMap(),
    val numbers: Map<AutoCompactNumberField, Int> = emptyMap(),
) {
    val isEmpty: Boolean get() = toggles.isEmpty() && numbers.isEmpty()

    fun toConfigUpdate(): AssistantConfigUpdate = AssistantConfigUpdate(
        mainCompactWindow = numbers[AutoCompactNumberField.MainCompactWindow],
        idleAutoCompact = toggles[AutoCompactToggleField.IdleAutoCompact],
        idleAutoCompactMinutes = numbers[AutoCompactNumberField.IdleAutoCompactMinutes],
        idleAutoCompactTokens = numbers[AutoCompactNumberField.IdleAutoCompactTokens],
        agyIdleAutoCompact = toggles[AutoCompactToggleField.AgyIdleAutoCompact],
        agyIdleAutoCompactMinutes = numbers[AutoCompactNumberField.AgyIdleAutoCompactMinutes],
        agyIdleAutoCompactTokens = numbers[AutoCompactNumberField.AgyIdleAutoCompactTokens],
        idleReleaseMinutes = numbers[AutoCompactNumberField.IdleReleaseMinutes],
    )

    fun matchesResponse(response: AssistantConfig): Boolean =
        toggles.all { (field, expected) -> field.value(response) == expected } &&
            numbers.all { (field, expected) -> field.value(response) == expected }
}

internal sealed interface AutoCompactFeedback {
    data object Idle : AutoCompactFeedback
    data object Saving : AutoCompactFeedback
    data object Saved : AutoCompactFeedback
    data object Unconfirmed : AutoCompactFeedback
    data object WrongAssistant : AutoCompactFeedback
    data class SaveError(val detail: String) : AutoCompactFeedback
}

internal sealed interface AutoCompactSaveOutcome {
    data class Saved(val config: AssistantConfig) : AutoCompactSaveOutcome
    data class Unconfirmed(val mainUnsupported: Boolean) : AutoCompactSaveOutcome
    data object WrongAssistant : AutoCompactSaveOutcome
    data class Failed(val message: String) : AutoCompactSaveOutcome
}

/** Computed form state matching Web `AutoCompactSettings.tsx`. */
internal data class AutoCompactFormState(
    val readOnly: Boolean,
    val legacy: Boolean,
    val toggleStates: Map<AutoCompactToggleField, Boolean>,
    val toggleEditable: Map<AutoCompactToggleField, Boolean>,
    val numberTexts: Map<AutoCompactNumberField, String>,
    val numberEditable: Map<AutoCompactNumberField, Boolean>,
    val invalidFields: Set<AutoCompactNumberField>,
    val patch: AutoCompactPatch,
    val hasPendingChanges: Boolean,
    val canSave: Boolean,
) {
    fun toggleOn(field: AutoCompactToggleField): Boolean = toggleStates[field] ?: field.defaultValue
    fun canEditToggle(field: AutoCompactToggleField): Boolean = toggleEditable[field] == true
    fun displayedText(field: AutoCompactNumberField): String = numberTexts[field] ?: field.defaultValue.toString()
    fun canEditNumber(field: AutoCompactNumberField): Boolean = numberEditable[field] == true
    fun isInvalid(field: AutoCompactNumberField): Boolean = field in invalidFields
}

internal fun evaluateAutoCompactForm(
    config: AssistantConfig?,
    owner: String,
    draft: AutoCompactDraft,
    mainUnsupported: Boolean,
    saving: Boolean,
): AutoCompactFormState {
    val readOnly = config == null || (config.manager != null && config.manager != owner)

    fun hasToggle(field: AutoCompactToggleField): Boolean = config != null && field.value(config) != null

    // Even a current Hub omits main_compact_window until set; the other seven are always effective values.
    // On an older Hub where all 8 fields are absent, every control stays disabled with the legacy notice.
    fun hasNumber(field: AutoCompactNumberField): Boolean = when (field) {
        AutoCompactNumberField.MainCompactWindow ->
            !mainUnsupported && config != null && config.hasAutoCompactSettings
        else -> config != null && field.value(config) != null
    }

    fun toggleOn(field: AutoCompactToggleField): Boolean =
        draft.toggles[field] ?: config?.let(field::value) ?: field.defaultValue

    fun canEditToggle(field: AutoCompactToggleField): Boolean = !readOnly && hasToggle(field)

    fun canEditNumber(field: AutoCompactNumberField): Boolean =
        !readOnly && hasNumber(field) && (field.parentToggle == null || toggleOn(field.parentToggle))

    fun savedNumber(field: AutoCompactNumberField): Int =
        config?.let(field::value) ?: field.defaultValue

    val toggleStates = AutoCompactToggleField.entries.associateWith(::toggleOn)
    val toggleEditable = AutoCompactToggleField.entries.associateWith(::canEditToggle)
    val numberEditable = AutoCompactNumberField.entries.associateWith(::canEditNumber)
    val numberTexts = AutoCompactNumberField.entries.associateWith { field ->
        if (numberEditable[field] == true) draft.numbers[field] ?: savedNumber(field).toString()
        else savedNumber(field).toString()
    }

    val invalidFields = linkedSetOf<AutoCompactNumberField>()
    val patchToggles = linkedMapOf<AutoCompactToggleField, Boolean>()
    val patchNumbers = linkedMapOf<AutoCompactNumberField, Int>()

    for (field in AutoCompactToggleField.entries) {
        val draftValue = draft.toggles[field] ?: continue
        if (toggleEditable[field] == true && draftValue != config?.let(field::value)) {
            patchToggles[field] = draftValue
        }
    }

    for (field in AutoCompactNumberField.entries) {
        val raw = draft.numbers[field] ?: continue
        if (numberEditable[field] != true) continue
        val trimmed = raw.trim()
        val parsed = trimmed.toIntOrNull()
        val valid = trimmed.isNotEmpty() && parsed != null && field.isValid(parsed)
        if (!valid) {
            invalidFields += field
        } else if (parsed != savedNumber(field)) {
            patchNumbers[field] = parsed
        }
    }

    val patch = AutoCompactPatch(toggles = patchToggles, numbers = patchNumbers)
    val hasPendingChanges = !patch.isEmpty || invalidFields.isNotEmpty()
    val canSave = !saving && !patch.isEmpty && invalidFields.isEmpty()
    val legacy = readOnly ||
        AutoCompactNumberField.entries.any { !hasNumber(it) } ||
        AutoCompactToggleField.entries.any { !hasToggle(it) }

    return AutoCompactFormState(
        readOnly = readOnly,
        legacy = legacy,
        toggleStates = toggleStates,
        toggleEditable = toggleEditable,
        numberTexts = numberTexts,
        numberEditable = numberEditable,
        invalidFields = invalidFields,
        patch = patch,
        hasPendingChanges = hasPendingChanges,
        canSave = canSave,
    )
}
