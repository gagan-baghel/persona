package persona.core.contracts

import kotlinx.serialization.encodeToString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ItemWithdrawnWireTest {
    @Test fun absentWithdrawnDefaultsToFalse() {
        val item = JsonCodec.decodeFromString<Item>(
            """{"id":"u1#0","seq":1,"role":"user","kind":"text","text":"Hello","client_msg_id":"msg-1"}""",
        )
        assertFalse(item.withdrawn)
        assertEquals("msg-1", item.clientMsgId)
    }

    @Test fun explicitFalseAndTrueWithdrawnDecodeAndRoundTrip() {
        val kept = JsonCodec.decodeFromString<Item>(
            """{"id":"u1#0","seq":1,"role":"user","kind":"text","text":"Hello","withdrawn":false}""",
        )
        assertFalse(kept.withdrawn)

        val withdrawnText = JsonCodec.decodeFromString<Item>(
            """{"id":"u2#0","seq":2,"role":"user","kind":"text","text":"Take this back","client_msg_id":"MSG-2","withdrawn":true}""",
        )
        val withdrawnImage = JsonCodec.decodeFromString<Item>(
            """{"id":"u2#1","seq":2,"role":"user","kind":"image","client_msg_id":"MSG-2","withdrawn":true}""",
        )
        assertTrue(withdrawnText.withdrawn)
        assertTrue(withdrawnImage.withdrawn)
        assertEquals("MSG-2", withdrawnText.clientMsgId)
        assertEquals("MSG-2", withdrawnImage.clientMsgId)

        val roundTripped = JsonCodec.decodeFromString<Item>(JsonCodec.encodeToString(withdrawnText))
        assertTrue(roundTripped.withdrawn)
        assertEquals(withdrawnText, roundTripped)

        assertTrue(MessageEcho.carries(withdrawnText, "msg-2"))
        assertTrue(MessageEcho.carries(withdrawnImage, "msg-2"))
    }
}
