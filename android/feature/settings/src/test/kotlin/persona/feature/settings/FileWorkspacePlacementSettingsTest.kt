package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEdit
import persona.core.contracts.UIPlacementEditResult
import persona.core.contracts.UIPlacementEditor
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.generated.*
import persona.core.designsystem.PersonaTheme
import persona.core.moduleapi.SecondaryAction
import persona.core.moduleapi.SecondaryPlacementRegion
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class FileWorkspacePlacementSettingsTest {
    @get:Rule val rule = createComposeRule()

    @Config(sdk = [35], qualifiers = "en-w360dp-h960dp-xhdpi")
    @Test fun workspaceActionsCanBeEnabledIndividually() = chooseBranches("default")

    @Config(sdk = [35], qualifiers = "en-w360dp-h960dp-xhdpi", fontScale = 2f)
    @Test fun workspaceActionsAtLargeText() = chooseBranches("large")

    private fun chooseBranches(size: String) {
        val workspace = SecondaryPlacementRegion.FileWorkspace
        val baseline = listOf(UIPlacementBucket(UIPlacementScope("global"), workspace.region.id, entries = workspace.actions.map {
            UIPlacementEntry(it.id, UIPlacementBinding(hosts = listOf("android")), it.defaultVisibility)
        }))
        val snapshot = UIPlacementSnapshot(UIPlacementLayout(baseline = baseline), UIPlacementRecommendation("current", baseline))
        val edits = mutableListOf<UIPlacementOp>()
        val editor = object : UIPlacementEditor {
            override val state = MutableStateFlow(UIPlacementEditorState(snapshot, UIPlacementAccess.Ready))
            override fun refresh() = Unit
            override suspend fun edit(preview: UIPlacementSnapshot, change: UIPlacementEdit): UIPlacementEditResult {
                edits += change.patch(preview).operations
                return UIPlacementEditResult.Saved
            }
        }
        val dark = mutableStateOf(false)
        rule.setContent {
            PersonaTheme(reduceMotion = true, darkTheme = dark.value) {
                InterfaceLayoutSettingsPage(editor, "Assistant", null, emptyList(), {}, {})
            }
        }
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasText("Files and Git"))
        rule.onNodeWithText("Files and Git").performClick()
        rule.onNodeWithText("Workspace tabs").performScrollTo().performClick()
        for (label in listOf("Code review", "Branches", "Stashes", "Push", "Stage or unstage all")) {
            rule.onNode(hasText(label) and hasText("Hide")).performScrollTo().assertIsEnabled()
        }
        System.getenv("PERSONA_PLACEMENT_SHOTS")?.let { dir ->
            for (theme in listOf("light", "dark")) {
                rule.runOnIdle { dark.value = theme == "dark" }
                val image = rule.onRoot().captureToImage().asAndroidBitmap()
                File(dir, "workspace-$size-$theme.png").outputStream().use { image.compress(Bitmap.CompressFormat.PNG, 100, it) }
            }
        }
        rule.onNodeWithText("Branches").performScrollTo().performClick()
        rule.onNode(hasText("Move to More") and hasClickAction()).performClick()
        rule.waitForIdle()
        val target = UIPlacementTarget(UIPlacementScope("android:compact"), workspace.region.id, SecondaryAction.GitBranches.id)
        assertEquals(UIPlacementSetVisibility(target = target, visibility = UIPlacementVisibility.More), edits.single())
    }
}
