package persona.android.navigation

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.android.di.GroupNames
import persona.android.di.inGroup
import persona.core.contracts.Artifact
import persona.core.contracts.ArtifactConfig
import persona.core.contracts.ArtifactDraft
import persona.core.contracts.ArtifactDraftDetailResponse
import persona.core.contracts.ArtifactDraftJsonRequest
import persona.core.contracts.ArtifactDraftPublishRequest
import persona.core.contracts.ArtifactLinkResponse
import persona.core.contracts.ArtifactListResponse
import persona.core.contracts.ArtifactNetworkLevel
import persona.core.contracts.ArtifactOwnerSessionResponse
import persona.core.contracts.ArtifactOwnerSessionsRevokeAllResponse
import persona.core.contracts.ArtifactPermanentDeleteResponse
import persona.core.contracts.ArtifactPreviewTokenResponse
import persona.core.contracts.ArtifactStateExportResult
import persona.core.contracts.ArtifactStateItem
import persona.core.contracts.ArtifactStateListResponse
import persona.core.contracts.ArtifactStateScope
import persona.core.contracts.ArtifactStateScopeTarget
import persona.core.contracts.ArtifactUpdateRequest
import persona.core.contracts.ArtifactVersion
import persona.core.contracts.api.ArtifactsApi
import persona.core.navigation.PublishedPagesRoute
import persona.feature.assistant.AssistantSidebarShade

class PublishedPagesNavigationTest {
    @Test
    fun publishedPagesRouteRegistersAsSidebarPlaceRoot() {
        assertTrue(retainsSidebarComposition(PublishedPagesRoute))
        assertTrue(isSidebarPlaceRoot(PublishedPagesRoute))
        assertEquals(PublishedPagesRoute, placeRootFor(PublishedPagesRoute))
        assertEquals("published", sidebarHostId(PublishedPagesRoute))
        assertEquals(AssistantSidebarShade.Published, sidebarShadeKey(PublishedPagesRoute))
    }

    @Test
    fun groupTranslationNamespacesArtifactAndDraftMachineIds() = runBlocking {
        val raw = object : ArtifactsApi {
            override suspend fun getConfig() = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com")
            override suspend fun listArtifacts() = ArtifactListResponse(
                artifacts = listOf(
                    Artifact(
                        artifactId = "art_1",
                        title = "Page",
                        sourceMachineId = "mac_1",
                        autoUpdateMachineId = "mac_1",
                    ),
                ),
            )
            override suspend fun getArtifactLink(id: String) = ArtifactLinkResponse("https://pages.example.com/s/$id/")
            override suspend fun mintPreviewToken(id: String) = ArtifactPreviewTokenResponse("https://pages.example.com/p/$id/")
            override suspend fun updateArtifact(id: String, patch: ArtifactUpdateRequest) =
                Artifact(artifactId = id, sourceMachineId = "mac_1")
            override suspend fun listVersions(id: String) = emptyList<ArtifactVersion>()
            override suspend fun restoreVersion(id: String, version: Int, expectedRevision: Long) =
                Artifact(artifactId = id, sourceMachineId = "mac_1")
            override suspend fun revokeArtifact(id: String, expectedRevision: Long) =
                Artifact(artifactId = id, sourceMachineId = "mac_1")
            override suspend fun republishArtifact(id: String, expectedRevision: Long, expiresInDays: Int) =
                Artifact(artifactId = id, sourceMachineId = "mac_1")
            override suspend fun listDrafts() = listOf(ArtifactDraft(draftId = "drf_1", sourceMachineId = "mac_1"))
            override suspend fun getDraft(draftId: String) =
                ArtifactDraftDetailResponse(ArtifactDraft(draftId = draftId, sourceMachineId = "mac_1"), "")
            override suspend fun createDraftJson(request: ArtifactDraftJsonRequest) = ArtifactDraftDetailResponse()
            override suspend fun createDraftUpload(
                bytes: ByteArray,
                contentType: String,
                title: String,
                summary: String?,
                networkLevel: ArtifactNetworkLevel?,
                allowDownloads: Boolean?,
                expiresInDays: Int?,
                targetArtifactId: String?,
                draftId: String?,
            ) = ArtifactDraftDetailResponse()
            override suspend fun publishDraft(draftId: String, request: ArtifactDraftPublishRequest) =
                Artifact(artifactId = "art_1", sourceMachineId = "mac_1")
            override suspend fun declineDraft(draftId: String, expectedRevision: Long) =
                ArtifactDraft(draftId = draftId, sourceMachineId = "mac_1")
            override suspend fun mintOwnerSession(artifactId: String) = ArtifactOwnerSessionResponse()
            override suspend fun revokeAllOwnerSessions() = ArtifactOwnerSessionsRevokeAllResponse(revoked = 3L)
            override suspend fun permanentDeleteArtifact(id: String, expectedRevision: Long) =
                ArtifactPermanentDeleteResponse(artifactId = id, deleted = true, auditId = "aud_$expectedRevision")
            override suspend fun listArtifactState(
                id: String,
                scope: ArtifactStateScope,
                prefix: String?,
                limit: Int?,
                cursor: String?,
                includeValues: Boolean,
            ) = ArtifactStateListResponse(
                items = listOf(ArtifactStateItem(key = "${prefix.orEmpty()}k1", scope = scope, rev = 2L)),
                nextCursor = if (includeValues) "cur_vals" else cursor,
                locked = true,
            )
            override suspend fun getArtifactStateItem(id: String, scope: ArtifactStateScope, key: String) =
                ArtifactStateItem(key = key, scope = scope, rev = 4L)
            override suspend fun deleteArtifactStateItem(
                id: String,
                scope: ArtifactStateScope,
                key: String,
                ifMatchRevision: Long?,
            ) = id == "art_1" && scope == ArtifactStateScope.PublicRead && key == "k1" && ifMatchRevision == 4L
            override suspend fun clearArtifactState(id: String, scope: ArtifactStateScopeTarget) =
                if (id == "art_1" && scope == ArtifactStateScopeTarget.Mine) 5 else 0
            override suspend fun exportArtifactState(id: String, scope: ArtifactStateScopeTarget) =
                ArtifactStateExportResult(
                    bytes = """{"id":"$id","scope":"${scope.wire}"}""".encodeToByteArray(),
                    filename = "page-data-$id.json",
                )
        }

        val grouped = raw.inGroup(GroupNames("grp2"))
        val art = grouped.listArtifacts().artifacts.single()
        assertEquals("mac_1~grp2", art.sourceMachineId)
        assertEquals("mac_1~grp2", art.autoUpdateMachineId)
        assertEquals("mac_1~grp2", grouped.listDrafts().single().sourceMachineId)

        // All 7 owner-session / permanent-delete / page-data endpoints forward transparently through inGroup(names).
        assertEquals(3L, grouped.revokeAllOwnerSessions().revoked)
        val deleted = grouped.permanentDeleteArtifact("art_1", expectedRevision = 7L)
        assertTrue(deleted.deleted)
        assertEquals("aud_7", deleted.auditId)

        val listed = grouped.listArtifactState(
            id = "art_1",
            scope = ArtifactStateScope.GuestAppend,
            prefix = "msg/",
            limit = 20,
            cursor = "c0",
            includeValues = true,
        )
        assertTrue(listed.locked)
        assertEquals("msg/k1", listed.items.single().key)
        assertEquals(ArtifactStateScope.GuestAppend, listed.items.single().scope)
        assertEquals("cur_vals", listed.nextCursor)

        val item = grouped.getArtifactStateItem("art_1", ArtifactStateScope.PublicRead, "k1")
        assertEquals(4L, item.rev)
        assertTrue(grouped.deleteArtifactStateItem("art_1", ArtifactStateScope.PublicRead, "k1", ifMatchRevision = 4L))
        assertEquals(5, grouped.clearArtifactState("art_1", ArtifactStateScopeTarget.Mine))

        val exported = grouped.exportArtifactState("art_1", ArtifactStateScopeTarget.All)
        assertEquals("page-data-art_1.json", exported.filename)
        assertEquals("""{"id":"art_1","scope":"all"}""", exported.bytes.decodeToString())
    }
}
