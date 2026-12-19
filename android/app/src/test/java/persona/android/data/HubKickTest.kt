package persona.android.data

import org.junit.Assert.assertEquals
import org.junit.Test
import persona.core.contracts.api.ConnectionState

class HubKickTest {
    @Test
    fun comingToTheFrontLeavesAConnectionThatIsUpAlone() {
        val kicked = ConnectionState.entries.filter(::needsKick).toSet()
        // A syncing connection (Updating) is up, and incompatible connections deliberately stopped reconnecting.
        assertEquals(
            ConnectionState.entries.toSet() - setOf(
                ConnectionState.Online,
                ConnectionState.Updating,
                ConnectionState.AppTooOld,
                ConnectionState.HubTooOld,
            ),
            kicked,
        )
    }
}
