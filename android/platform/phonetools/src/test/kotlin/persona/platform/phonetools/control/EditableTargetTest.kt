package persona.platform.phonetools.control

import android.view.accessibility.AccessibilityNodeInfo
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/** Which field `input_text` and `fill_verification_code` write into (#29602). */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class EditableTargetTest {
    private val addressBar = AccessibilityNodeInfo()
    private val lockedField = AccessibilityNodeInfo()
    private val codeField = AccessibilityNodeInfo()
    private val label = AccessibilityNodeInfo()
    private val labelInput = AccessibilityNodeInfo()

    // Robolectric's AccessibilityNodeInfo.equals needs a source view, so nodes are compared by identity.
    private val editableNodes = listOf(addressBar, codeField, labelInput)

    private fun collected(ref: String, node: AccessibilityNodeInfo, editable: Boolean, focused: Boolean = false) =
        CollectedNode(
            element = UiElement(
                ref = ref, role = "text", name = "", centerX = 0, centerY = 0, bounds = listOf(0, 0, 10, 10),
                editable = editable, focused = focused,
            ),
            node = node,
        )

    private val screen = listOf(
        collected("@e1", addressBar, editable = true),
        collected("@e2", lockedField, editable = false),
        collected("@e3", codeField, editable = true),
        collected("@e4", label, editable = false),
    )

    private fun target(nodes: List<CollectedNode>?, ref: String?) = editableTarget(
        nodes,
        ref,
        isEditable = { node -> editableNodes.any { it === node } },
        editableDescendant = { if (it === label) labelInput else null },
    )

    @Test
    fun aNamedEditableFieldIsTheTarget() {
        assertSame(codeField, target(screen, "@e3"))
        assertSame(codeField, target(screen, "E3"))
    }

    @Test
    fun aNamedElementWithAnEditableDescendantWritesIntoTheDescendant() {
        assertSame(labelInput, target(screen, "@e4"))
    }

    @Test
    fun aNamedFieldThatCannotTakeTextIsNotReplacedByAnotherField() {
        // The read-only code field must not send the code to the address bar, the first editable field on screen.
        assertNull(target(screen, "@e2"))
    }

    @Test
    fun aNamedRefThatDoesNotResolveWritesNothing() {
        assertNull(target(screen, "@e9"))
        assertNull(target(null, "@e3"))
    }

    @Test
    fun withoutARefTheFocusedFieldThenTheFirstEditableOneIsUsed() {
        val focused = listOf(
            collected("@e1", addressBar, editable = true),
            collected("@e3", codeField, editable = true, focused = true),
        )
        assertSame(codeField, target(focused, null))
        assertSame(codeField, target(focused, "  "))
        assertSame(addressBar, target(screen, null))
        assertNull(target(null, null))
    }
}
