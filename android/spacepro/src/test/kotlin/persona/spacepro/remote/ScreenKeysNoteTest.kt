package persona.spacepro.remote

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class ScreenKeysNoteTest {
    @Test
    fun keysThatWentLeaveNoNote() {
        assertNull(ScreenPageScripts.keysNote(ScreenPageScripts.KeysResult.Sent, typedText = true))
        assertNull(ScreenPageScripts.keysNote(ScreenPageScripts.KeysResult.Sent, typedText = false))
    }

    @Test
    fun aMissingMethodAsksForAHubUpdateEitherWay() {
        assertEquals(
            ScreenPageScripts.KeysNote.HubTooOld,
            ScreenPageScripts.keysNote(ScreenPageScripts.KeysResult.Missing, typedText = true),
        )
        assertEquals(
            ScreenPageScripts.KeysNote.HubTooOld,
            ScreenPageScripts.keysNote(ScreenPageScripts.KeysResult.Missing, typedText = false),
        )
    }

    @Test
    fun onlyTypedTextIsSaidToBeKept() {
        assertEquals(
            ScreenPageScripts.KeysNote.TextKept,
            ScreenPageScripts.keysNote(ScreenPageScripts.KeysResult.NotReady, typedText = true),
        )
        // A chord pressed while the page loads has no text to keep.
        assertEquals(
            ScreenPageScripts.KeysNote.TryAgain,
            ScreenPageScripts.keysNote(ScreenPageScripts.KeysResult.NotReady, typedText = false),
        )
    }

    @Test
    fun goingLiveClearsStillConnectingNotesOnly() {
        assertNull(ScreenPageScripts.keysNoteAfterPhase(ScreenPageScripts.KeysNote.TryAgain, ScreenPhase.Live))
        assertNull(ScreenPageScripts.keysNoteAfterPhase(ScreenPageScripts.KeysNote.TextKept, ScreenPhase.Live))
        assertEquals(
            ScreenPageScripts.KeysNote.HubTooOld,
            ScreenPageScripts.keysNoteAfterPhase(ScreenPageScripts.KeysNote.HubTooOld, ScreenPhase.Live),
        )
        assertEquals(
            ScreenPageScripts.KeysNote.TryAgain,
            ScreenPageScripts.keysNoteAfterPhase(ScreenPageScripts.KeysNote.TryAgain, ScreenPhase.Connecting),
        )
        assertNull(ScreenPageScripts.keysNoteAfterPhase(null, ScreenPhase.Live))
    }
}
