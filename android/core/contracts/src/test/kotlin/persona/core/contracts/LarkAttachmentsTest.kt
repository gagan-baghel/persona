package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.LARK_ATTACHMENTS_FEATURE
import persona.core.contracts.api.LARK_ATTACHMENT_REPLY_FEATURE
import persona.core.contracts.api.LarkAttachmentLimits
import persona.core.contracts.api.LarkAttachmentRoute

/** #576 G121: shared Lark attachment constants, MIME rules, timeout budget, and route gates. */
class LarkAttachmentsTest {
    @Test fun stillPicturesSendAsImagesWhileAnimatedAndVectorSendAsFiles() {
        assertTrue(LarkAttachmentLimits.sendsAsImage("image/jpeg"))
        assertTrue(LarkAttachmentLimits.sendsAsImage("image/png"))
        assertTrue(LarkAttachmentLimits.sendsAsImage("image/webp"))
        assertTrue(LarkAttachmentLimits.sendsAsImage("IMAGE/HEIC"))
        assertFalse(LarkAttachmentLimits.sendsAsImage("image/gif"))
        assertFalse(LarkAttachmentLimits.sendsAsImage("image/svg+xml"))
        assertFalse(LarkAttachmentLimits.sendsAsImage("image/x-icon"))
        assertFalse(LarkAttachmentLimits.sendsAsImage("image/vnd.adobe.photoshop"))
        assertFalse(LarkAttachmentLimits.sendsAsImage("application/pdf"))
        assertFalse(LarkAttachmentLimits.sendsAsImage(null))
    }

    @Test fun uploadTimeoutBudgetMatches128KiBPerSecondPlus60sWith180sFloor() {
        assertEquals(180L, LarkAttachmentLimits.uploadTimeoutSeconds(0L))
        assertEquals(180L, LarkAttachmentLimits.uploadTimeoutSeconds(10L * 1024L * 1024L))
        // 100 MiB = 800 * 128 KiB -> 800 + 60 = 860 seconds (~14.3 min)
        assertEquals(860L, LarkAttachmentLimits.uploadTimeoutSeconds(LarkAttachmentLimits.MAX_FILE_BYTES))
        assertEquals(860L, LarkAttachmentLimits.uploadTimeoutSeconds(LarkAttachmentLimits.MAX_FILE_BYTES * 2))
    }

    @Test fun featureGatesRequireAttachmentReplyForQuotesAndThreads() {
        assertTrue(LarkAttachmentLimits.attachmentsSupported(emptySet()))
        assertTrue(LarkAttachmentLimits.attachmentsSupported(setOf(LARK_ATTACHMENTS_FEATURE)))
        assertFalse(LarkAttachmentLimits.attachmentsSupported(setOf("lark")))

        assertTrue(LarkAttachmentLimits.routeAllowed(LarkAttachmentRoute(), setOf("lark")))
        assertTrue(LarkAttachmentLimits.routeAllowed(LarkAttachmentRoute(replyTo = "om_1"), emptySet()))
        assertFalse(LarkAttachmentLimits.routeAllowed(LarkAttachmentRoute(replyTo = "om_1"), setOf(LARK_ATTACHMENTS_FEATURE)))
        assertTrue(LarkAttachmentLimits.routeAllowed(LarkAttachmentRoute(replyTo = "om_1", thread = true), setOf(LARK_ATTACHMENT_REPLY_FEATURE)))
    }

    @Test fun routeResolvesEffectiveThreadRootOnlyForThreadReplies() {
        assertFalse(LarkAttachmentRoute(replyTo = "om_1", thread = false).isThread)
        assertNull(LarkAttachmentRoute(replyTo = "om_1", thread = false).effectiveThreadRoot)
        assertFalse(LarkAttachmentRoute(replyTo = null, thread = true).isThread)
        assertEquals("om_1", LarkAttachmentRoute(replyTo = "om_1", thread = true).effectiveThreadRoot)
        assertEquals("om_root", LarkAttachmentRoute(replyTo = "om_2", thread = true, threadRoot = "om_root").effectiveThreadRoot)
    }
}
