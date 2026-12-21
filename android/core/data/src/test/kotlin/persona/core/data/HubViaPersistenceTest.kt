package persona.core.data

import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.MeshHub

/**
 * Verifies persistence of primary credentials and answering mesh member candidates (`via` / `via_fp`)
 * across cold-start reload without breaking legacy pairing decoding (#22445).
 */
class HubViaPersistenceTest {
    private val json = Json { ignoreUnknownKeys = true; encodeDefaults = true }

    @Test fun persistedMemberRouteSurvivesColdStartSerializationWithPinAndSystemOrigin() {
        val centerId = "center-hub"
        val memberId = "member-hub"
        val centerFp = "A".repeat(43)
        val memberFp = "B".repeat(43)
        val scope = StoredScope(centerId, "gen-1")

        // Persist primary hub + learned mesh containing answering member candidate (as ConnectionRuntime.addLocked does).
        val added = GroupsDocument().addPairedHub(scope, "Office Hub", now = 1000L, newId = { "g00000001" })
        val mesh = listOf(
            MeshHub(hubId = centerId, name = "Office Hub", online = true, self = true, center = true),
            MeshHub(
                hubId = memberId,
                name = "Cloud Member",
                endpoints = listOf("https://member.example.com:18662"),
                fp = memberFp,
                tlsPort = 18662,
                online = true,
                center = false,
            ),
        )
        val learned = added.document.learn(centerId, "Office Hub", mesh, now = 1000L)

        // Round-trip GroupsDocument and HubCredentials through JSON (simulating encrypted cold-start reload).
        val encodedDoc = json.encodeToString(GroupsDocument.serializer(), learned.document)
        val restoredDoc = json.decodeFromString(GroupsDocument.serializer(), encodedDoc)
        val group = restoredDoc.groups.single()
        assertEquals(centerId, group.centerHubId)
        assertEquals(centerId, group.home.hubId)
        assertEquals("Office Hub", group.home.name)
        val restoredMember = group.mesh.single()
        assertEquals(memberId, restoredMember.hubId)
        assertEquals(listOf("https://member.example.com:18662"), restoredMember.endpoints)
        assertEquals(memberFp, restoredMember.fp)
        assertEquals(18662, restoredMember.tlsPort)

        val creds = HubCredentials(
            hubAddress = "https://center.internal:18662",
            hubId = centerId,
            fp = centerFp,
            candidateAddresses = listOf("https://center.internal:18662"),
            deviceToken = "jd_center_token",
            deviceId = "dev_1",
            systemOrigins = listOf("proxy-member.example.com:443"),
        )
        val restoredCreds = json.decodeFromString(
            HubCredentials.serializer(),
            json.encodeToString(HubCredentials.serializer(), creds),
        )
        assertEquals(creds, restoredCreds)
        assertEquals(listOf("proxy-member.example.com:443"), restoredCreds.systemOrigins)
    }

    @Test fun legacyGroupsDocumentAndCredentialsDecodeWithoutNewFields() {
        val oldDoc = """{"version":1,"groups":[{"id":"g00000001","storage":{"hubId":"h1","generation":"g1"},"hubs":[{"hubId":"h1","generation":"g1","pairedAt":1}],"createdAt":1}],"primary":"g00000001","selected":"g00000001"}"""
        val decoded = json.decodeFromString(GroupsDocument.serializer(), oldDoc)
        assertEquals("h1", decoded.groups.single().home.hubId)
        assertTrue(decoded.groups.single().mesh.isEmpty())
        assertEquals(null, decoded.groups.single().centerHubId)
    }
}
