package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextClearance
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.time.Instant
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.DirectionDetailRead
import persona.core.contracts.api.DirectionEndedTask
import persona.core.contracts.api.DirectionFiledSession
import persona.core.contracts.api.DirectionFilingResult
import persona.core.contracts.api.DirectionNotesConflictException
import persona.core.contracts.api.DirectionNotesResult
import persona.core.contracts.api.ExternalBinding
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalBindingLookup
import persona.core.contracts.api.ExternalBindingSummary
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalEffectivePolicy
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalPolicyBatchReadResponse
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalScopedPolicy
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalSummaryRange
import persona.core.contracts.api.ExternalSummaryWindow
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.contracts.api.ExternalTodoView
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme

/**
 * 360dp Robolectric visual verification captures for [DirectionDetailPage] (overview with full tasks,
 * completed tasks, filed sessions, and edit name / notes conflict sheets) in Glass Light & Dark.
 * Writes PNGs only to `-Dpersona.shots=<dir>` (or `build/direction-detail-shots`), never inside git.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class DirectionDetailShotsTest {
    @get:Rule val rule = createComposeRule()

    private fun outDir(): File = File(System.getProperty("persona.shots") ?: "build/direction-detail-shots").also { it.mkdirs() }

    private fun fixtureApi(conflictOnce: Boolean = false): ExternalSourcesApi = object : ExternalSourcesApi {
        private var shouldConflict = conflictOnce
        override suspend fun listBindings(targetKind: String?, targetId: String?, provider: String?, externalRef: ExternalRef?) =
            emptyList<ExternalBinding>()

        override suspend fun saveBinding(input: ExternalBindingInput, id: String?) = throw UnsupportedOperationException()
        override suspend fun deleteBinding(id: String) = Unit
        override suspend fun lookupBindings(externalRef: ExternalRef) = ExternalBindingLookup()
        override suspend fun bindingSummary(
            provider: String?,
            channel: String?,
            range: ExternalSummaryRange,
            window: ExternalSummaryWindow?,
        ) = ExternalBindingSummary()

        override suspend fun readPolicy(externalRef: ExternalRef) = ExternalScopedPolicy(externalRef)
        override suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>) = ExternalPolicyBatchReadResponse()
        override suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy) = ExternalScopedPolicy(externalRef, policy)
        override suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String?) = ExternalEffectivePolicy(externalRef)
        override suspend fun directions() = listOf(
            ExternalDirectionInfo(
                id = "dir-1",
                name = "Product launch",
                project = "persona",
                notes = "Keep every release small, verify dark/light contrast, and review user-facing copy.",
                notesAt = "2026-12-10T10:00:00.000Z",
            ),
            ExternalDirectionInfo(id = "dir-2", name = "Reliability & ops"),
        )

        override suspend fun todos() = listOf(
            ExternalTodoInfo(id = "t-1", title = "Approve store listing copy", directionId = "dir-1", view = ExternalTodoView(section = "needs_you")),
            ExternalTodoInfo(id = "t-2", title = "Verify Android release build", directionId = "dir-1", view = ExternalTodoView(section = "working")),
            ExternalTodoInfo(id = "t-3", title = "Wait for partner webhook review", directionId = "dir-1", view = ExternalTodoView(section = "waiting")),
            ExternalTodoInfo(id = "t-4", title = "Check crash-free telemetry", directionId = "dir-1", view = ExternalTodoView(section = "just_finished")),
            ExternalTodoInfo(id = "t-5", title = "Draft release notes", directionId = "dir-1", view = ExternalTodoView(section = "todo")),
            ExternalTodoInfo(id = "t-6", title = "Post announcement to channel", directionId = "dir-1", view = ExternalTodoView(section = "todo")),
        )

        override suspend fun readDirectionDetail(id: String, before: String?, limit: Int?) = DirectionDetailRead(
            id = "dir-1",
            name = "Product launch",
            notes = "Keep every release small, verify dark/light contrast, and review user-facing copy.",
            notesAt = "2026-12-10T10:00:00.000Z",
            sessions = listOf(
                DirectionFiledSession("mac-1", "s-1", "Release verification", source = "owner", at = "2026-12-10T09:30:00Z", state = "needs_you"),
                DirectionFiledSession("mac-1", "s-2", "QA checklist chat", assistant = true, source = "leader", at = "2026-12-10T08:45:00Z", state = "working"),
                DirectionFiledSession("mac-2", "s-3", "Packaging helper", source = "owner", at = "2026-12-09T18:00:00Z", state = "computer_offline"),
            ),
            endedTasks = listOf(
                DirectionEndedTask("done-1", "Audit localization coverage", "done", doneAt = "2026-12-09T15:00:00Z"),
                DirectionEndedTask("cancel-1", "Remove legacy banner", "cancelled", cancelledAt = "2026-12-08T11:00:00Z"),
            ),
            more = false,
        )

        override suspend fun renameDirection(id: String, name: String) = name
        override suspend fun updateDirectionNotes(id: String, notes: String, notesAt: String?): DirectionNotesResult {
            if (shouldConflict) {
                shouldConflict = false
                throw DirectionNotesConflictException(
                    "Changed elsewhere",
                    "Server notes: prioritize accessibility checks first.",
                    "2026-12-10T10:30:00.000Z",
                )
            }
            return DirectionNotesResult(notes, "2026-12-10T11:00:00.000Z")
        }

        override suspend fun fileSessionToDirection(machineId: String, sessionId: String, direction: String?) =
            DirectionFilingResult(direction, "dir-1", true)
    }

    private fun savePng(name: String, captureRoot: Boolean = false) {
        val node = if (captureRoot) rule.onRoot() else rule.onNodeWithTag("shot-frame")
        val bmp = node.captureToImage().asAndroidBitmap()
        File(outDir(), "$name.png").outputStream().use { out ->
            bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
        }
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun captureEnglishOverviewAndSheetsLightAndDark() = captureSuite("en", includeSheets = true)

    @Config(sdk = [35], qualifiers = "zh-w360dp-h1400dp-xhdpi")
    @Test fun captureChineseOverviewLightAndDark() = captureSuite("zh", includeSheets = false)

    private fun captureSuite(lang: String, includeSheets: Boolean) {
        val now = Instant.parse("2026-12-10T12:00:00Z").toEpochMilli()
        var dark by mutableStateOf(false)
        var run by mutableIntStateOf(0)
        var api by mutableStateOf(fixtureApi(conflictOnce = true))

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                key(run) {
                    Box(Modifier.testTag("shot-frame").width(360.dp).height(1360.dp).background(PersonaTheme.palette.background)) {
                        DirectionDetailPage(
                            api = api,
                            directionId = "dir-1",
                            onBack = {},
                            onOpenTodo = {},
                            onOpenSession = { _, _, _ -> },
                            nowMillis = { now },
                        )
                    }
                }
            }
        }

        for (isDark in listOf(false, true)) {
            val mode = if (isDark) "dark" else "light"
            dark = isDark
            api = fixtureApi(conflictOnce = true)
            run++
            rule.waitForIdle()

            // Expand full active tasks and completed tasks for the overview shot
            rule.onNodeWithTag("direction-active-todos-toggle").performClick()
            rule.onNodeWithTag("direction-completed-toggle").performClick()
            rule.waitForIdle()
            savePng("direction-detail-overview-$lang-glass-$mode")

            if (includeSheets) {
                // Rename sheet
                rule.onNodeWithTag("direction-edit-name-action").performClick()
                rule.waitForIdle()
                savePng("direction-detail-rename-$lang-glass-$mode", captureRoot = true)
                rule.onNodeWithTag("direction-rename-cancel").performClick()
                rule.waitForIdle()

                // Notes edit sheet with 409 conflict banner
                rule.onNodeWithTag("direction-edit-notes-action").performClick()
                rule.waitForIdle()
                rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("direction-notes-input")), useUnmergedTree = true)
                    .performTextClearance()
                rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("direction-notes-input")), useUnmergedTree = true)
                    .performTextInput("Updated local notes draft before conflict.")
                rule.waitForIdle()
                rule.onNodeWithTag("direction-notes-save").performClick()
                rule.waitForIdle()
                savePng("direction-detail-notes-conflict-$lang-glass-$mode", captureRoot = true)
            }
        }
    }
}
