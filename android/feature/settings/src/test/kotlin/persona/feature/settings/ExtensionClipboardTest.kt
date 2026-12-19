package persona.feature.settings

import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.ExtensionViewAction
import persona.core.contracts.generated.ExtensionCopyAction

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class ExtensionClipboardTest {
    private val clipboard get() = requireNotNull(ApplicationProvider.getApplicationContext<Context>()
        .getSystemService(ClipboardManager::class.java))

    @Config(sdk = [30, 35])
    @Test fun sensitiveCopyIsLocalMarkedAndClearedOnlyAtExpiry() = runTest {
        val model = ExtensionViewModel(object : ExtensionApiStub() {}, "demo", "home")
        val action = ExtensionCopyAction("sample", true, 5, "Code", "Done")
        val outcome = model.press(ExtensionViewAction("not-a-callback", copy = action))
        assertEquals(action, outcome.copy)
        assertTrue(ExtensionClipboard(this).write(clipboard, requireNotNull(outcome.copy)))
        val clip = requireNotNull(clipboard.primaryClip)
        assertEquals("Code", clip.description.label)
        assertTrue(clip.description.extras!!.getBoolean(ClipDescription.EXTRA_IS_SENSITIVE))
        advanceTimeBy(4_999)
        assertEquals("sample", clipboard.primaryClip!!.getItemAt(0).text)
        advanceTimeBy(1)
        runCurrent()
        assertFalse(clipboard.hasPrimaryClip())
    }

    @Test fun expiryLeavesLaterCopiesAloneEvenWithIdenticalText() = runTest {
        val writer = ExtensionClipboard(this)
        for (replacement in listOf("another", "sample")) {
            assertTrue(writer.write(clipboard, ExtensionCopyAction("sample", clearAfterSeconds = 5)))
            clipboard.setPrimaryClip(ClipData.newPlainText("Other", replacement))
            advanceTimeBy(5_001)
            assertEquals(replacement, clipboard.primaryClip!!.getItemAt(0).text)
        }
        assertTrue(writer.write(clipboard, ExtensionCopyAction("sample", clearAfterSeconds = 5)))
        advanceTimeBy(2_000)
        assertTrue(writer.write(clipboard, ExtensionCopyAction("sample", clearAfterSeconds = 300)))
        advanceTimeBy(299_999)
        assertTrue(clipboard.hasPrimaryClip())
        advanceTimeBy(1)
        runCurrent()
        assertFalse(clipboard.hasPrimaryClip())
    }
}
