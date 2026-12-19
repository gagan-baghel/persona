package persona.core.contracts

import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ArtifactsContractTest {
    @Test
    fun decodesConfigAndUnknownEnumsSafely() {
        val raw = """
            {
              "enabled": true,
              "public_origin": "https://pages.example.com",
              "mode": "path",
              "default_network": "future_level",
              "default_allow_downloads": true,
              "default_expiry_days": 30,
              "globally_paused": false,
              "limits": {
                "max_site_bytes": 52428800,
                "max_file_bytes": 10485760,
                "max_files_per_site": 1000,
                "max_active_per_owner": 100,
                "max_versions_per_site": 20,
                "max_pending_drafts_per_owner": 20,
                "max_total_hub_bytes": 5368709120
              },
              "extra_future_field": { "ignored": true }
            }
        """.trimIndent()

        val cfg = JsonCodec.decodeFromString(ArtifactConfig.serializer(), raw)
        assertTrue(cfg.enabled)
        assertEquals("https://pages.example.com", cfg.publicOrigin)
        assertEquals(ArtifactNetworkLevel.Unknown, cfg.defaultNetwork)
        assertTrue(cfg.defaultAllowDownloads)
        assertEquals(30, cfg.defaultExpiryDays)
        assertEquals(1000, cfg.limits.maxFilesPerSite)
    }

    @Test
    fun decodesArtifactListWithMalformedOptionalTimestampDropped() {
        val raw = """
            {
              "globally_paused": true,
              "artifacts": [
                {
                  "artifact_id": "art_1",
                  "title": "Trip Plan",
                  "status": "active",
                  "expired": false,
                  "current_version": 3,
                  "revision": 7,
                  "network_level": "standard",
                  "allow_downloads": false,
                  "entry_path": "index.html",
                  "content_sha256": "abc123",
                  "total_bytes": 2048,
                  "file_count": 2,
                  "source_kind": "agent_session",
                  "source_machine_name": "Studio",
                  "source_session_title": "Trip planner",
                  "auto_update_enabled": true,
                  "can_toggle_auto_update": true,
                  "expires_at": "not-a-timestamp",
                  "view_count": 42,
                  "created_at": "2026-12-14T10:00:00Z",
                  "updated_at": "2026-12-14T11:00:00Z"
                }
              ]
            }
        """.trimIndent()

        val list = JsonCodec.decodeFromString(ArtifactListResponse.serializer(), raw)
        assertTrue(list.globallyPaused)
        assertEquals(1, list.artifacts.size)
        val art = list.artifacts.single()
        assertEquals("art_1", art.artifactId)
        assertEquals(ArtifactStatus.Active, art.status)
        assertEquals(ArtifactSourceKind.AgentSession, art.sourceKind)
        assertNull(art.expiresAt)
        assertEquals(42L, art.viewCount)
        assertEquals(7L, art.revision)
    }

    @Test
    fun parsesWebPublishConfirmCardPayload() {
        val json = Json.parseToJsonElement(
            """
            {
              "draft_id": "drf_1",
              "revision": 2,
              "content_sha256": "sha_1",
              "preview_url": "https://pages.example.com/p/tok123/",
              "title": "Weekly Report",
              "summary": "Summary text",
              "target_artifact_id": "art_9",
              "network_level": "open",
              "allow_downloads": true,
              "suggested_expiry_days": -1,
              "current_expires_at": "2026-12-20T00:00:00Z",
              "allow_auto_update_opt_in": true,
              "file_count": 4,
              "total_bytes": 12288,
              "fallback_reason": "secret_suspected",
              "warnings": [
                { "kind": "secret_suspected", "file": "app.js", "line": 14, "snippet": "api_key=..." }
              ],
              "source_kind": "agent_session",
              "source_machine_name": "Laptop",
              "source_session_title": "Build report"
            }
            """.trimIndent(),
        )

        val payload = parseArtifactConfirmPayload(json)
        assertNotNull(payload)
        payload!!
        assertEquals("drf_1", payload.draftId)
        assertEquals(2L, payload.revision)
        assertEquals("sha_1", payload.contentSha256)
        assertTrue(payload.isUpdate)
        assertEquals(ARTIFACT_EXPIRY_KEEP_CURRENT, payload.suggestedExpiryDays)
        assertEquals(ArtifactNetworkLevel.Open, payload.networkLevel)
        assertTrue(payload.allowDownloads)
        assertTrue(payload.allowAutoUpdateOptIn)
        assertEquals(1, payload.warnings.size)
        assertEquals("app.js", payload.warnings.single().file)
        assertEquals(14, payload.warnings.single().line)
    }

    @Test
    fun rejectsMalformedConfirmPayloadMissingRequiredBinding() {
        val missingSha = Json.parseToJsonElement("""{"draft_id":"drf_1","revision":1,"title":"Test"}""")
        assertNull(parseArtifactConfirmPayload(missingSha))

        val zeroRevision = Json.parseToJsonElement("""{"draft_id":"drf_1","revision":0,"content_sha256":"abc","title":"Test"}""")
        assertNull(parseArtifactConfirmPayload(zeroRevision))
    }

    @Test
    fun classifiesArtifactsApiExceptionCodes() {
        val changed = ArtifactsApiException("draft_changed", "Draft changed", 409)
        assertTrue(changed.isDraftChanged)
        assertFalse(changed.isUnavailableEndpoint)

        val oldHub404 = ArtifactsApiException("not_found", "Not found", 404)
        assertTrue(oldHub404.isUnavailableEndpoint)

        val oldHub405 = ArtifactsApiException(null, "Method not allowed", 405)
        assertTrue(oldHub405.isUnavailableEndpoint)

        val enroll = ArtifactsApiException("owner_enrollment_required", "Needs approval", 403)
        assertTrue(enroll.isOwnerEnrollmentRequired)

        val linkKey = ArtifactsApiException("link_key_unavailable", "Key gone", 409)
        assertTrue(linkKey.isLinkKeyUnavailable)

        val notActive = ArtifactsApiException("not_active", "Page not active", 409)
        assertTrue(notActive.isNotActive)
        assertFalse(notActive.isNotFound)

        val notFound = ArtifactsApiException("not_found", "Page missing", 404)
        assertTrue(notFound.isNotFound)
        assertFalse(notFound.isNotActive)
    }

    @Test
    fun omitsExpiresInDaysOnKeepCurrentPublishAndEncodesDraftReuseFields() {
        val keepCurrentPublish = JsonCodec.encodeToString(
            ArtifactDraftPublishRequest.serializer(),
            ArtifactDraftPublishRequest(
                expectedRevision = 3,
                contentSha256 = "sha_v3",
                confirmed = true,
                expiresInDays = null,
                autoUpdate = false,
            ),
        )
        assertFalse("expires_in_days should be omitted when keeping current expiry", keepCurrentPublish.contains("expires_in_days"))
        assertTrue(keepCurrentPublish.contains("\"confirmed\":true"))
        assertTrue(keepCurrentPublish.contains("\"auto_update\":false"))

        val jsonDraft = JsonCodec.encodeToString(
            ArtifactDraftJsonRequest.serializer(),
            ArtifactDraftJsonRequest(
                draftId = "drf_reuse",
                title = "Updated Guide",
                summary = "",
                networkLevel = ArtifactNetworkLevel.Standard,
                allowDownloads = false,
                targetArtifactId = "art_live",
                suggestedExpiryDays = null,
                html = "<h1>v2</h1>",
            ),
        )
        assertTrue(jsonDraft.contains("\"draft_id\":\"drf_reuse\""))
        assertTrue(jsonDraft.contains("\"target_artifact_id\":\"art_live\""))
        assertTrue(jsonDraft.contains("\"summary\":\"\""))
        assertFalse(jsonDraft.contains("suggested_expiry_days"))
    }

    @Test
    fun decodesStateEnumsAndUnknownFutureValuesSafely() {
        val raw = """
            {
              "items": [
                {
                  "key": "prefs/theme",
                  "scope": "mine",
                  "value": { "dark": true },
                  "rev": 3,
                  "bytes": 13,
                  "updated_at": "2026-12-15T01:00:00Z",
                  "updated_by": "owner_page"
                },
                {
                  "key": "guest/001",
                  "scope": "guest-append",
                  "value": { "name": "Alex", "text": "Great!" },
                  "rev": 1,
                  "bytes": 32,
                  "updated_at": "2026-12-15T01:05:00Z",
                  "updated_by": "guest",
                  "by": "guest"
                },
                {
                  "key": "future/item",
                  "scope": "future-scope-v2",
                  "rev": 2,
                  "bytes": 8,
                  "updated_at": "bad-timestamp",
                  "updated_by": "future_robot",
                  "by": "future_author"
                }
              ],
              "next_cursor": "Y3Vyc29yMQ",
              "usage": {
                "mine_bytes": 120,
                "mine_keys": 2,
                "public_read_bytes": 80,
                "public_read_keys": 1,
                "guest_append_bytes": 40,
                "guest_append_keys": 1
              },
              "owner_bytes": 512,
              "limits": {
                "max_value_bytes": 262144,
                "max_page_bytes": 10485760,
                "max_page_keys": 5000,
                "max_owner_bytes": 104857600
              },
              "locked": true
            }
        """.trimIndent()

        val list = JsonCodec.decodeFromString(ArtifactStateListResponse.serializer(), raw)
        assertTrue(list.locked)
        assertEquals("Y3Vyc29yMQ", list.nextCursor)
        assertEquals(512L, list.ownerBytes)
        assertEquals(240L, list.usage.totalBytes)
        assertEquals(4, list.usage.totalKeys)
        assertEquals(200L, list.usage.ownerBytes)
        assertEquals(3, list.usage.ownerKeys)
        assertEquals(120L, list.usage.bytesFor(ArtifactStateScope.Mine))
        assertEquals(80L, list.usage.bytesFor(ArtifactStateScope.PublicRead))
        assertEquals(40L, list.usage.bytesFor(ArtifactStateScope.GuestAppend))
        assertEquals(0L, list.usage.bytesFor(ArtifactStateScope.Unknown))
        assertEquals(4, list.usage.keysFor(ArtifactStateScopeTarget.All))
        assertEquals(2, list.usage.keysFor(ArtifactStateScopeTarget.Mine))

        assertEquals(3, list.items.size)
        val first = list.items[0]
        assertEquals(ArtifactStateScope.Mine, first.scope)
        assertEquals(ArtifactStateWriter.OwnerPage, first.updatedBy)
        assertNull(first.by)

        val second = list.items[1]
        assertEquals(ArtifactStateScope.GuestAppend, second.scope)
        assertEquals(ArtifactStateWriter.Guest, second.updatedBy)
        assertEquals(ArtifactStateEntryAuthor.Guest, second.by)

        val third = list.items[2]
        assertEquals(ArtifactStateScope.Unknown, third.scope)
        assertEquals(ArtifactStateWriter.Unknown, third.updatedBy)
        assertEquals(ArtifactStateEntryAuthor.Unknown, third.by)
        assertNull(third.updatedAt)

        // Direct closed-set round-trip & unknown fallback checks
        assertEquals(ArtifactStateScope.PublicRead, ArtifactStateScope.fromWire("PUBLIC-READ"))
        assertEquals(ArtifactStateScope.Unknown, ArtifactStateScope.fromWire("future"))
        assertEquals(ArtifactStateScopeTarget.All, ArtifactStateScopeTarget.fromWire("all"))
        assertEquals(ArtifactStateScopeTarget.Unknown, ArtifactStateScopeTarget.fromWire("future"))
        assertEquals(ArtifactStateWriter.OwnerApp, ArtifactStateWriter.fromWire("owner_app"))
        assertEquals(ArtifactStateWriter.Assistant, ArtifactStateWriter.fromWire("assistant"))
        assertEquals(ArtifactStateWriter.Unknown, ArtifactStateWriter.fromWire("unknown_writer"))
        assertEquals(ArtifactStateEntryAuthor.Owner, ArtifactStateEntryAuthor.fromWire("owner"))
        assertEquals(ArtifactStateEntryAuthor.Unknown, ArtifactStateEntryAuthor.fromWire("bot"))
    }

    @Test
    fun redactsClaimUrlInOwnerSessionToStringAndClassifiesPermanentDeleteErrors() {
        val secret = "https://pages.example.com/s/tok/__persona/claim?c=super_secret_code"
        val session = ArtifactOwnerSessionResponse(
            publicUrl = "https://pages.example.com/s/tok/",
            claimUrl = secret,
            claimExpiresAt = "2026-12-15T02:00:00Z",
        )
        assertFalse(session.toString().contains("super_secret_code"))
        assertTrue(session.toString().contains("<redacted>"))

        val revokedResp = JsonCodec.decodeFromString(
            ArtifactOwnerSessionsRevokeAllResponse.serializer(),
            """{"revoked":4}""",
        )
        assertEquals(4L, revokedResp.revoked)

        val deletedResp = JsonCodec.decodeFromString(
            ArtifactPermanentDeleteResponse.serializer(),
            """{"artifact_id":"art_1","deleted":true,"audit_id":"99"}""",
        )
        assertTrue(deletedResp.deleted)
        assertEquals("art_1", deletedResp.artifactId)
        assertEquals("99", deletedResp.auditId)

        val notRevoked = ArtifactsApiException("not_revoked", "Must revoke first", 409)
        assertTrue(notRevoked.isNotRevoked)
        assertFalse(notRevoked.isRevisionConflict)

        val conflict = ArtifactsApiException("revision_conflict", "Stale", 409)
        assertTrue(conflict.isRevisionConflict)
        assertTrue(conflict.isDraftChanged)
    }
}
