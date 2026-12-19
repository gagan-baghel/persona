package persona.platform.notify

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.FleetItem
import persona.core.contracts.FleetState
import persona.core.contracts.Interaction
import persona.core.contracts.SenderOption
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.generated.VoiceLintHardBlock
import persona.core.contracts.generated.VoiceLintHardBlockCode
import persona.core.contracts.generated.VoiceLintLang
import persona.core.contracts.generated.VoiceLintReport
import persona.core.contracts.generated.VoiceLintSoftHint
import persona.core.contracts.generated.VoiceLintSoftHintCode
import persona.core.domain.answer.OutboundDraftHash

class SenderPermissionQuickAllowGuardTest {
    private val senderPermission = Interaction(
        id = "ix-sender-1",
        machineId = "m1",
        sessionId = "s1",
        kind = "permission",
        toolName = "lark_send",
        senderOptions = listOf(
            SenderOption(key = "bot:1", label = "Bot", connector = "larkcli", identity = "bot", disabled = false),
            SenderOption(key = "user:1", label = "Me", connector = "lark", identity = "user", disabled = false),
        ),
        defaultSender = "bot:1",
    )

    @Test
    fun notificationPolicyBlocksQuickAllowForSenderOptionPermission() {
        val actions = NotificationPolicy.actions(senderPermission)
        assertEquals(listOf("deny"), actions.map { it.key })
        assertNull(NotificationPolicy.resolution(senderPermission, "allow", null))
        assertEquals(false, NotificationPolicy.resolution(senderPermission, "deny", null)?.allow)
    }

    @Test
    fun ongoingStatusOmitsQuickAllowForSenderOptionPermission() {
        val fleet = FleetState(
            phase = "needsYou",
            needsYou = 1,
            items = listOf(
                FleetItem(
                    id = "m1/s1",
                    title = "Session",
                    kind = "permission",
                    interaction = senderPermission.id,
                ),
            ),
        )
        val status = OngoingStatus.from(
            state = ConnectionState.Online,
            fleet = fleet,
            pending = listOf(senderPermission),
        )
        val keys = status.action?.buttons?.mapNotNull { it.key }.orEmpty()
        assertEquals(listOf("deny"), keys)
        assertTrue("allow" !in keys)
    }

    @Test
    fun notificationAndOngoingBlockHardBlocksButKeepSoftHintsQuickApprovableWithHash() {
        val hardBlockCard = Interaction(
            id = "ix-voice-hard",
            machineId = "m1",
            sessionId = "s1",
            kind = "permission",
            toolName = "lark_send",
            editableText = "Ship 🚀🎉 now",
            draftSha256 = OutboundDraftHash.sha256Hex("Ship 🚀🎉 now"),
            lintReport = VoiceLintReport(
                lang = VoiceLintLang.En,
                hardBlocks = listOf(VoiceLintHardBlock(code = VoiceLintHardBlockCode.NEWSTATUS, msg = "New status")),
            ),
        )
        assertEquals(listOf("deny"), NotificationPolicy.actions(hardBlockCard).map { it.key })
        assertNull(NotificationPolicy.resolution(hardBlockCard, "allow", null))
        assertEquals(false, NotificationPolicy.resolution(hardBlockCard, "deny", null)?.allow)

        val hardFleet = FleetState(
            phase = "needsYou",
            needsYou = 1,
            items = listOf(FleetItem(id = "m1/s1", title = "Session", kind = "permission", interaction = hardBlockCard.id)),
        )
        val hardOngoing = OngoingStatus.from(ConnectionState.Online, hardFleet, pending = listOf(hardBlockCard))
        assertEquals(listOf("deny"), hardOngoing.action?.buttons?.mapNotNull { it.key }.orEmpty())

        val softHintCard = hardBlockCard.copy(
            id = "ix-voice-soft",
            lintReport = VoiceLintReport(
                lang = VoiceLintLang.En,
                softHints = listOf(VoiceLintSoftHint(code = VoiceLintSoftHintCode.EMOJI, msg = "Avoid emoji")),
            ),
        )
        assertEquals(listOf("deny", "allow"), NotificationPolicy.actions(softHintCard).map { it.key })
        val softRes = NotificationPolicy.resolution(softHintCard, "allow", null)
        assertEquals(true, softRes?.allow)
        assertEquals("a7173d6f2f27a86bc92ace6e12ededf9407587403158f09a72c81ddfb7aa0c5d", softRes?.approvedTextSha256)

        val softFleet = FleetState(
            phase = "needsYou",
            needsYou = 1,
            items = listOf(FleetItem(id = "m1/s1", title = "Session", kind = "permission", interaction = softHintCard.id)),
        )
        val softOngoing = OngoingStatus.from(ConnectionState.Online, softFleet, pending = listOf(softHintCard))
        assertEquals(listOf("deny", "allow"), softOngoing.action?.buttons?.mapNotNull { it.key }.orEmpty())
    }
}
