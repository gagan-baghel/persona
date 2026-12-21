package persona.feature.assistant.settings

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.MemoryFile

class AutoCompactSettingsStateTest {
    private class FakeApi(
        var stored: AssistantConfig,
    ) : AssistantSettingsApi {
        val writes = mutableListOf<AssistantConfigUpdate>()
        var failWith: String? = null
        var echoOverride: ((AssistantConfigUpdate, AssistantConfig) -> AssistantConfig)? = null

        override suspend fun config(): AssistantConfig = stored

        override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
            writes += update
            failWith?.let { error(it) }
            val applied = stored.copy(
                mainCompactWindow = update.mainCompactWindow ?: stored.mainCompactWindow,
                idleAutoCompact = update.idleAutoCompact ?: stored.idleAutoCompact,
                idleAutoCompactMinutes = update.idleAutoCompactMinutes ?: stored.idleAutoCompactMinutes,
                idleAutoCompactTokens = update.idleAutoCompactTokens ?: stored.idleAutoCompactTokens,
                agyIdleAutoCompact = update.agyIdleAutoCompact ?: stored.agyIdleAutoCompact,
                agyIdleAutoCompactMinutes = update.agyIdleAutoCompactMinutes ?: stored.agyIdleAutoCompactMinutes,
                agyIdleAutoCompactTokens = update.agyIdleAutoCompactTokens ?: stored.agyIdleAutoCompactTokens,
                idleReleaseMinutes = update.idleReleaseMinutes ?: stored.idleReleaseMinutes,
            )
            val response = echoOverride?.invoke(update, applied) ?: applied
            stored = response
            return response
        }

        override suspend fun memory(): List<MemoryFile> = emptyList()
        override suspend fun deleteMemory(name: String) = Unit
    }

    private class FakeZone : TimezoneChoice {
        override val phoneZone: String = "UTC"
        override var followPhone: Boolean = false
    }

    @Test fun validatesIntegerRangesAndAllowsZeroOnlyForMainWindow() {
        val config = fullConfig()

        // Empty, decimal, non-numeric, and out-of-range inputs fail validation and disable Save.
        val badDraft = AutoCompactDraft(
            numbers = mapOf(
                AutoCompactNumberField.MainCompactWindow to "99999",
                AutoCompactNumberField.IdleAutoCompactMinutes to "0",
                AutoCompactNumberField.IdleAutoCompactTokens to "9999",
                AutoCompactNumberField.AgyIdleAutoCompactMinutes to "1441",
                AutoCompactNumberField.AgyIdleAutoCompactTokens to "12.5",
                AutoCompactNumberField.IdleReleaseMinutes to "",
            ),
        )
        val bad = evaluateAutoCompactForm(config, "assistant", badDraft, mainUnsupported = false, saving = false)
        assertEquals(AutoCompactNumberField.entries.toSet(), bad.invalidFields)
        assertTrue(bad.patch.isEmpty)
        assertTrue(bad.hasPendingChanges)
        assertFalse(bad.canSave)

        // Zero is valid for main_compact_window and produces an explicit 0 patch; boundary min/max pass too.
        val validDraft = AutoCompactDraft(
            numbers = mapOf(
                AutoCompactNumberField.MainCompactWindow to "0",
                AutoCompactNumberField.IdleAutoCompactMinutes to "1",
                AutoCompactNumberField.IdleAutoCompactTokens to "10000000",
                AutoCompactNumberField.AgyIdleAutoCompactMinutes to "1440",
                AutoCompactNumberField.AgyIdleAutoCompactTokens to "10000",
                AutoCompactNumberField.IdleReleaseMinutes to "55",
            ),
        )
        val valid = evaluateAutoCompactForm(config, "assistant", validDraft, mainUnsupported = false, saving = false)
        assertTrue(valid.invalidFields.isEmpty())
        assertTrue(valid.canSave)
        assertEquals(0, valid.patch.numbers[AutoCompactNumberField.MainCompactWindow])
        assertEquals(1, valid.patch.numbers[AutoCompactNumberField.IdleAutoCompactMinutes])
        assertEquals(10_000_000, valid.patch.numbers[AutoCompactNumberField.IdleAutoCompactTokens])
        assertEquals(1_440, valid.patch.numbers[AutoCompactNumberField.AgyIdleAutoCompactMinutes])
        assertEquals(10_000, valid.patch.numbers[AutoCompactNumberField.AgyIdleAutoCompactTokens])
        assertEquals(55, valid.patch.numbers[AutoCompactNumberField.IdleReleaseMinutes])
    }

    @Test fun noEffectiveChangeDisablesSave() {
        val config = fullConfig(mainCompactWindow = null)
        // Main window omitted by hub defaults to 400000; typing 400000 is not an effective change.
        val unchanged = evaluateAutoCompactForm(
            config = config,
            owner = "assistant",
            draft = AutoCompactDraft(
                toggles = mapOf(AutoCompactToggleField.IdleAutoCompact to true),
                numbers = mapOf(
                    AutoCompactNumberField.MainCompactWindow to "400000",
                    AutoCompactNumberField.IdleReleaseMinutes to "20",
                ),
            ),
            mainUnsupported = false,
            saving = false,
        )
        assertTrue(unchanged.invalidFields.isEmpty())
        assertTrue(unchanged.patch.isEmpty)
        assertFalse(unchanged.hasPendingChanges)
        assertFalse(unchanged.canSave)
        assertFalse(unchanged.legacy)
    }

    @Test fun disablingToggleDisablesDependentFieldsAndIgnoresTheirInvalidDrafts() {
        val config = fullConfig()
        val draft = AutoCompactDraft(
            toggles = mapOf(
                AutoCompactToggleField.IdleAutoCompact to false,
                AutoCompactToggleField.AgyIdleAutoCompact to false,
            ),
            numbers = mapOf(
                AutoCompactNumberField.IdleAutoCompactMinutes to "bad",
                AutoCompactNumberField.IdleAutoCompactTokens to "0",
                AutoCompactNumberField.AgyIdleAutoCompactMinutes to "99999",
                AutoCompactNumberField.AgyIdleAutoCompactTokens to "",
            ),
        )
        val evaluated = evaluateAutoCompactForm(config, "assistant", draft, mainUnsupported = false, saving = false)
        assertFalse(evaluated.canEditNumber(AutoCompactNumberField.IdleAutoCompactMinutes))
        assertFalse(evaluated.canEditNumber(AutoCompactNumberField.IdleAutoCompactTokens))
        assertFalse(evaluated.canEditNumber(AutoCompactNumberField.AgyIdleAutoCompactMinutes))
        assertFalse(evaluated.canEditNumber(AutoCompactNumberField.AgyIdleAutoCompactTokens))
        // Disabled fields fall back to saved numbers and never block saving the toggle change.
        assertEquals("30", evaluated.displayedText(AutoCompactNumberField.IdleAutoCompactMinutes))
        assertEquals("300000", evaluated.displayedText(AutoCompactNumberField.IdleAutoCompactTokens))
        assertTrue(evaluated.invalidFields.isEmpty())
        assertTrue(evaluated.canSave)
        assertEquals(
            mapOf(
                AutoCompactToggleField.IdleAutoCompact to false,
                AutoCompactToggleField.AgyIdleAutoCompact to false,
            ),
            evaluated.patch.toggles,
        )
        assertTrue(evaluated.patch.numbers.isEmpty())
    }

    @Test fun sparseSaveUpdatesConfigAndExplicitlySendsZeroMainWindow() = runTest {
        val api = FakeApi(fullConfig(mainCompactWindow = null))
        val state = AssistantSettingsState(api, FakeZone())
        state.load()

        val form = evaluateAutoCompactForm(
            config = state.state.value.config,
            owner = "assistant",
            draft = AutoCompactDraft(
                numbers = mapOf(
                    AutoCompactNumberField.MainCompactWindow to "0",
                    AutoCompactNumberField.IdleReleaseMinutes to "35",
                ),
            ),
            mainUnsupported = false,
            saving = false,
        )
        val outcome = state.saveAutoCompact(form.patch, expectedOwner = "assistant")
        assertTrue(outcome is AutoCompactSaveOutcome.Saved)
        assertEquals(1, api.writes.size)
        val written = api.writes.single()
        assertEquals(0, written.mainCompactWindow)
        assertEquals(35, written.idleReleaseMinutes)
        assertNull(written.idleAutoCompact)
        assertNull(written.idleAutoCompactMinutes)
        assertNull(written.idleAutoCompactTokens)
        assertNull(written.agyIdleAutoCompact)
        assertNull(written.agyIdleAutoCompactMinutes)
        assertNull(written.agyIdleAutoCompactTokens)

        assertEquals(0, state.state.value.config?.mainCompactWindow)
        assertEquals(35, state.state.value.config?.idleReleaseMinutes)
    }

    @Test fun unconfirmedMainWindowMarksMainUnsupportedAndPreservesConfig() = runTest {
        val initial = fullConfig(mainCompactWindow = null)
        val api = FakeApi(initial).apply {
            // Simulate older hub ignoring main_compact_window and echoing null for it.
            echoOverride = { _, applied -> applied.copy(mainCompactWindow = null) }
        }
        val state = AssistantSettingsState(api, FakeZone())
        state.load()

        val form = evaluateAutoCompactForm(
            config = state.state.value.config,
            owner = "assistant",
            draft = AutoCompactDraft(numbers = mapOf(AutoCompactNumberField.MainCompactWindow to "500000")),
            mainUnsupported = false,
            saving = false,
        )
        val outcome = state.saveAutoCompact(form.patch, expectedOwner = "assistant")
        assertEquals(AutoCompactSaveOutcome.Unconfirmed(mainUnsupported = true), outcome)
        assertEquals(initial, state.state.value.config)

        val degraded = evaluateAutoCompactForm(
            config = state.state.value.config,
            owner = "assistant",
            draft = AutoCompactDraft(),
            mainUnsupported = true,
            saving = false,
        )
        assertFalse(degraded.canEditNumber(AutoCompactNumberField.MainCompactWindow))
        assertTrue(degraded.legacy)
    }

    @Test fun mismatchedFieldEchoAndWrongAssistantAndFailureAreRejected() = runTest {
        val initial = fullConfig()
        val api = FakeApi(initial)
        val state = AssistantSettingsState(api, FakeZone())
        state.load()

        val patch = AutoCompactPatch(numbers = mapOf(AutoCompactNumberField.IdleReleaseMinutes to 40))

        // 1. Wrong assistant manager in response.
        api.echoOverride = { _, applied -> applied.copy(manager = "work") }
        assertEquals(AutoCompactSaveOutcome.WrongAssistant, state.saveAutoCompact(patch, expectedOwner = "assistant"))
        assertEquals(20, state.state.value.config?.idleReleaseMinutes)

        // 2. Unconfirmed value mismatch on right assistant.
        api.stored = initial
        api.echoOverride = { _, applied -> applied.copy(idleReleaseMinutes = 20) }
        assertEquals(AutoCompactSaveOutcome.Unconfirmed(mainUnsupported = false), state.saveAutoCompact(patch, expectedOwner = "assistant"))
        assertEquals(20, state.state.value.config?.idleReleaseMinutes)

        // 3. Server/network error returns Failed with detail and keeps stored config intact.
        api.stored = initial
        api.echoOverride = null
        api.failWith = "hub offline"
        assertEquals(AutoCompactSaveOutcome.Failed("hub offline"), state.saveAutoCompact(patch, expectedOwner = "assistant"))
        assertEquals(20, state.state.value.config?.idleReleaseMinutes)
    }

    @Test fun legacyHubAndNonOwnerAreReadOnlyAndDegradeGracefully() {
        val legacyHub = AssistantConfig(manager = "assistant", machineId = "laptop")
        assertFalse(legacyHub.hasAutoCompactSettings)
        val legacyForm = evaluateAutoCompactForm(legacyHub, "assistant", AutoCompactDraft(), mainUnsupported = false, saving = false)
        assertTrue(legacyForm.legacy)
        assertFalse(legacyForm.canSave)
        AutoCompactToggleField.entries.forEach { assertFalse(legacyForm.canEditToggle(it)) }
        AutoCompactNumberField.entries.forEach { assertFalse(legacyForm.canEditNumber(it)) }

        val nonOwner = evaluateAutoCompactForm(fullConfig(manager = "work"), "assistant", AutoCompactDraft(), mainUnsupported = false, saving = false)
        assertTrue(nonOwner.readOnly)
        assertTrue(nonOwner.legacy)
        AutoCompactToggleField.entries.forEach { assertFalse(nonOwner.canEditToggle(it)) }
        AutoCompactNumberField.entries.forEach { assertFalse(nonOwner.canEditNumber(it)) }
    }

    private fun fullConfig(
        manager: String? = "assistant",
        mainCompactWindow: Int? = 400_000,
    ) = AssistantConfig(
        manager = manager,
        machineId = "laptop",
        mainCompactWindow = mainCompactWindow,
        idleAutoCompact = true,
        idleAutoCompactMinutes = 30,
        idleAutoCompactTokens = 300_000,
        agyIdleAutoCompact = true,
        agyIdleAutoCompactMinutes = 10,
        agyIdleAutoCompactTokens = 200_000,
        idleReleaseMinutes = 20,
    )
}
