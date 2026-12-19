package persona.platform.shortcuts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.Interaction

class SupervisorHeldShortcutGuardTest {
    private val heldPermission = Interaction(
        id = "ix-held",
        machineId = "m1",
        sessionId = "s1",
        kind = "permission",
        toolName = "Bash",
        createdAt = "2026-12-09T01:00:00Z",
        delegating = true,
    )

    private val ownerPermission = Interaction(
        id = "ix-owner",
        machineId = "m1",
        sessionId = "s1",
        kind = "permission",
        toolName = "Bash",
        createdAt = "2026-12-09T01:05:00Z",
        delegating = false,
    )

    @Test fun shortcutPendingSkipsSupervisorHeldCards() {
        assertNull(ShortcutText.pending(listOf(heldPermission)))
        assertEquals("ix-owner", ShortcutText.pending(listOf(heldPermission, ownerPermission))?.id)
    }

    @Test fun shortcutResolutionRefusesSupervisorHeldCards() {
        assertNull(ShortcutText.resolution(heldPermission))
        assertEquals(true, ShortcutText.resolution(ownerPermission)?.allow)
    }
}
