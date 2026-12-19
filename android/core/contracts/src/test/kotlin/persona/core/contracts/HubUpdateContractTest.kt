package persona.core.contracts

import java.io.File
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.HubUpdateStatus

// The hub broadcasts the shared status from docs/operations/hub-update.md, "In the App".
class HubUpdateContractTest {
    @Test fun anUpdateEventDecodes() {
        val event = ServerEvent.decode("""{"type":"hub_update","update":{"version":"1.42.0","build":420,"channel":"release",
            "can_update":true,"state":"downloading","progress":"12/40 MB","busy":[],"auto":false,"auto_notice":true,"confirmed":true}}""")
        val update = (event as HubUpdateEvent).update
        assertEquals("downloading", (update.state).zhAny())
        assertEquals("12/40 MB", (update.progress).zhAny())
        assertTrue(update.working && update.autoNotice)
    }

    @Test fun withoutTheStatusItIsNotOne() {
        assertNull(ServerEvent.decode("""{"type":"hub_update"}"""))
    }

    @Test fun itRoundTrips() {
        val event = HubUpdateEvent(HubUpdateStatus(version = "1.0.0", state = "idle"))
        assertEquals(event, ServerEvent.decode(JsonCodec.encodeToString(ServerEvent.serializer(), event)))
    }

    @Test fun controlledStatusAndLegacyStatusDecodeWithTheSameClient() {
        val fixture = File(System.getProperty("persona.repo.root"), "spec/fixtures/hub-upgrade/events.json")
        val cases = JsonCodec.parseToJsonElement(fixture.readText()).jsonObject.getValue("cases").jsonArray
        for (sample in cases) {
            val row = sample.jsonObject
            val event = row.getValue("event").jsonObject
            val wire = event.getValue("update").jsonObject
            val update = (ServerEvent.decode(event.toString()) as HubUpdateEvent).update
            assertEquals(row.getValue("state").jsonPrimitive.content, update.state)
            assertEquals(row.getValue("working").jsonPrimitive.boolean, update.working)
            if (row.getValue("name").jsonPrimitive.content == "pinned Docker") {
                assertFalse(update.canUpdate)
                assertEquals("ghcr.io/nwverse/persona", update.image?.name)
                assertEquals("1.0.0", update.image?.tag)
                assertTrue(update.image?.pinned == true)
            } else {
                assertTrue(update.canUpdate && update.latest?.held?.isNotEmpty() == true)
            }
            assertEquals(update, JsonCodec.decodeFromJsonElement(HubUpdateStatus.serializer(), wire))
            assertEquals(update.copy(upgrade = null), JsonCodec.decodeFromJsonElement(HubUpdateStatus.serializer(), JsonObject(wire - "upgrade")))
        }
    }

    @Test fun helloDecodesUpdateCompatFields() {
        val event = ServerEvent.decode("""{"type":"hello","features":["x"],"channel":"release","build":202611021500,"protocol":1,"min_client_protocol":2,"min_app_build":95}""")
        val hello = event as Hello
        assertEquals("release", (hello.channel).zhAny())
        assertEquals(202611021500L, hello.build)
        assertEquals(1, hello.protocol)
        assertEquals(2, hello.minClientProtocol)
        assertEquals(95L, hello.minAppBuild)
    }

    @Test fun helloDecodesTwelveDigitMinAppBuildWithoutOverflow() {
        val event = ServerEvent.decode(
            """{"type":"hello","features":["x"],"channel":"release","build":202612042247,"protocol":2,"min_client_protocol":2,"min_app_build":202612042247}""",
        )
        val hello = event as Hello
        assertEquals(202612042247L, hello.minAppBuild)
        assertEquals(
            persona.core.contracts.api.HubCompat.AppTooOld,
            persona.core.contracts.api.HubCompat.of(hello, appBuild = 202612042246L),
        )
        assertEquals(
            persona.core.contracts.api.HubCompat.Ok,
            persona.core.contracts.api.HubCompat.of(hello, appBuild = 202612042247L),
        )
    }

    @Test fun hubUpdateEventPreservesRedactedFlagAndMergesPrivateFields() {
        val redactedEvent = ServerEvent.decode(
            """{"type":"hub_update","redacted":true,"update":{"version":"0.22.0","build":202612190001,"channel":"release","can_update":true,"state":"available","latest":{"version":"0.23.0","build":202612200001,"newer":true}}}""",
        ) as HubUpdateEvent
        assertTrue(redactedEvent.redacted)
        assertEquals(redactedEvent, ServerEvent.decode(JsonCodec.encodeToString(ServerEvent.serializer(), redactedEvent)))

        val unredactedEvent = ServerEvent.decode(
            """{"type":"hub_update","update":{"version":"0.22.0","build":202612190001,"channel":"release","can_update":true,"state":"available"}}""",
        ) as HubUpdateEvent
        assertFalse(unredactedEvent.redacted)

        val epoch = persona.core.contracts.generated.HubUpgradeEpoch("11111111111111111111111111111111")
        val candidate = persona.core.contracts.generated.HubUpgradeCandidateID("22222222222222222222222222222222")
        val client = persona.core.contracts.generated.HubUpgradeClient(
            name = "My Phone",
            platform = "android",
            version = "0.21.0",
            online = true,
        )
        val authorized = HubUpdateStatus(
            version = "0.22.0",
            build = 202612190001L,
            channel = "release",
            source = "release",
            canUpdate = true,
            state = "available",
            hideUpdateNotice = true,
            latest = persona.core.contracts.api.HubRelease(
                version = "0.23.0",
                build = 202612200001L,
                newer = true,
                notes = "Important release notes",
            ),
            confirmClientCompat = "scoped-token-42",
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = epoch,
                revision = 3,
                candidateId = candidate,
                risk = persona.core.contracts.generated.HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
                previouslyIncompatibleCount = 0,
                affectedClients = listOf(client),
            ),
        )
        val redactedNewer = authorized.copy(
            hideUpdateNotice = null,
            latest = authorized.latest!!.copy(notes = null),
            confirmClientCompat = null,
            upgrade = authorized.upgrade!!.copy(revision = 4, affectedClients = null),
        )
        val merged = authorized.mergingRedactedEvent(redactedNewer)
        assertEquals("Important release notes", merged.latest?.notes)
        assertEquals(listOf(client), merged.upgrade?.affectedClients)
        assertEquals("scoped-token-42", merged.confirmClientCompat)
        assertEquals(true, merged.hideUpdateNotice)
        assertEquals(4, merged.upgrade?.revision)

        // Older revision in the same epoch is ignored.
        val stale = redactedNewer.copy(upgrade = authorized.upgrade!!.copy(revision = 2, affectedClients = null))
        assertEquals(merged, merged.mergingRedactedEvent(stale))

        // Changed incompatible count clears stale device details and confirmation token.
        val changedCount = redactedNewer.copy(
            upgrade = authorized.upgrade!!.copy(revision = 5, newlyIncompatibleCount = 2, affectedClients = null),
        )
        val updated = merged.mergingRedactedEvent(changedCount)
        assertNull(updated.upgrade?.affectedClients)
        assertNull(updated.confirmClientCompat)
        assertEquals("Important release notes", updated.latest?.notes)
    }

    @Test fun legacyN1HelloAndUpdateStatusDecodeWithoutNewFields() {
        val legacyHello = ServerEvent.decode("""{"type":"hello","features":["x"],"channel":"release","build":100,"protocol":1}""") as Hello
        assertEquals(1, legacyHello.protocol)
        assertNull(legacyHello.minClientProtocol)
        assertNull(legacyHello.minAppBuild)
        assertEquals(persona.core.contracts.api.HubCompat.Ok, persona.core.contracts.api.HubCompat.of(legacyHello, appBuild = 10))

        val legacyStatus = JsonCodec.decodeFromString<HubUpdateStatus>(
            """{"version":"0.16.0","build":160,"channel":"release","can_update":true,"state":"available","latest":{"version":"0.17.0","build":170,"newer":true}}""",
        )
        assertNull(legacyStatus.upgrade)
        assertNull(legacyStatus.confirmClientCompat)
        assertFalse(legacyStatus.isHardBlocked)
        assertFalse(legacyStatus.isClientCompatWarning)
    }

    @Test fun authorizedUpgradeStatusDecodesTwoTierRiskAffectedClientsAndConfirmationToken() {
        val raw = """{
            "version":"0.17.0","build":170,"channel":"release","can_update":true,"state":"available","auto":true,
            "latest":{"version":"0.18.0","build":180,"newer":true},
            "confirm_client_compat":"token-123",
            "upgrade":{
                "epoch":"11111111111111111111111111111111","revision":3,
                "candidate_id":"22222222222222222222222222222222",
                "risk":"client_compat_warning",
                "newly_incompatible_count":2,
                "previously_incompatible_count":1,
                "affected_clients":[
                    {"name":"My Phone","platform":"android","version":"0.16.0","build":"160","online":true,"previously_incompatible":false,"collapsed":false},
                    {"name":"Old Tablet","platform":"ios","version":"0.15.0","build":"150","online":false,"last_seen":"2026-10-01T00:00:00Z","previously_incompatible":true,"collapsed":true}
                ],
                "checks":[{"category":"client","severity":"warning","code":"client_incompatible","affected":["active_clients","offline_clients"],"next_step":"update_client"}]
            }
        }"""
        val status = JsonCodec.decodeFromString<HubUpdateStatus>(raw)
        assertEquals("token-123", status.confirmClientCompat)
        assertTrue(status.isClientCompatWarning)
        assertTrue(status.isAutoPausedForClientCompat)
        assertFalse(status.isHardBlocked)
        val upgrade = status.upgrade!!
        assertEquals(2, upgrade.newlyIncompatibleCount)
        assertEquals(1, upgrade.previouslyIncompatibleCount)
        val clients = upgrade.affectedClients.orEmpty()
        assertEquals(2, clients.size)
        assertTrue(clients[0].online)
        assertTrue(clients[1].collapsed)
        assertTrue(clients[1].previouslyIncompatible)
    }

    @Test fun unknownFutureUpgradeRiskFailsClosedAsHardBlock() {
        val raw = """{
            "version":"0.17.0","build":170,"channel":"release","can_update":true,"state":"available","auto":true,
            "latest":{"version":"0.18.0","build":180,"newer":true},
            "confirm_client_compat":"token-ignored",
            "upgrade":{
                "epoch":"11111111111111111111111111111111","revision":4,
                "risk":"future_database_lock"
            }
        }"""
        val status = JsonCodec.decodeFromString<HubUpdateStatus>(raw)
        assertEquals(persona.core.contracts.generated.HubUpgradeRisk.Unknown("future_database_lock"), status.upgrade?.risk)
        assertTrue(status.isHardBlocked)
        assertFalse(status.isClientCompatWarning)
        assertFalse(status.isAutoPausedForClientCompat)
        assertEquals(
            persona.core.contracts.api.HubNotice.UpgradeBlocked("0.18.0", 180),
            persona.core.contracts.api.HubNotice.of(status),
        )

        val blankRisk = status.copy(
            upgrade = status.upgrade!!.copy(risk = persona.core.contracts.generated.HubUpgradeRisk.Unknown("")),
        )
        assertFalse(blankRisk.isHardBlocked)
    }

    @Test fun channelSwitchAndCancelFieldsDecodeAndDefaultSafelyOnLegacyHubs() {
        val raw = """{
            "version":"web-dev-abcdef123456-202612131200","build":202612131200,"channel":"release",
            "source":"beta","can_update":true,"can_cancel":true,"cancelling":true,"supports_preview":true,
            "state":"building","development":{"configured":true,"branch":"main"}
        }"""
        val status = JsonCodec.decodeFromString<HubUpdateStatus>(raw)
        assertTrue(status.canCancel)
        assertTrue(status.cancelling)
        assertTrue(status.supportsPreview)
        assertEquals("beta", status.effectiveSource)
        assertEquals("web-dev", status.runningChannel)
        assertTrue(status.working)

        val legacy = JsonCodec.decodeFromString<HubUpdateStatus>(
            """{"version":"1.40.0","build":400,"channel":"release","can_update":true,"state":"idle"}""",
        )
        assertFalse(legacy.canCancel)
        assertFalse(legacy.cancelling)
        assertFalse(legacy.supportsPreview)
        assertEquals("release", legacy.effectiveSource)
        assertEquals("release", legacy.runningChannel)
        assertNull(legacy.development)
    }

    @Test fun hubChangelogAndPreferenceDecodeFullAndFallbackPayloads() {
        val raw = """{
            "head_sha":"abc123def456",
            "since_sha":"000111222333",
            "locale":"zh-Hans",
            "has_user_facing_changes":true,
            "summary_status":"cached",
            "summary_pending":false,
            "truncated":true,
            "auto_popup_enabled":true,
            "highlights":[
                {
                    "title":"Manual mark as read",
                    "description":"Keep chats unread until you mark them.",
                    "pr_number":7356,
                    "pr_url":"https://github.com/nwverse/persona/pull/7356",
                    "try_it":{
                        "action":"toggle",
                        "setting_key":"sessions.read_settings",
                        "settings_path":"/settings/hub#read-group",
                        "enabled":false
                    }
                },
                {
                    "title":"Orchestration policy",
                    "description":"Choose how independently the assistant works.",
                    "try_it":{
                        "action":"open_settings",
                        "setting_key":"assistant.orchestration_policy",
                        "settings_path":"/settings/automation#orchestration-policy"
                    }
                }
            ],
            "changes":[
                {"kind":"feature","title":"Add Hub What's New","pr_number":31370,"pr_url":"https://github.com/nwverse/persona/pull/31370"},
                {"kind":"fix","title":"Fix reconnect race"},
                {"kind":"performance","title":"Speed up sync"},
                {"kind":"improvement","title":"Polish dark mode"},
                {"kind":"future_kind","title":"New category from newer hub"}
            ],
            "unknown_future_field":{"ok":true}
        }"""
        val changelog = JsonCodec.decodeFromString<persona.core.contracts.api.HubChangelog>(raw)
        assertEquals("abc123def456", changelog.headSha)
        assertEquals("000111222333", changelog.sinceSha)
        assertEquals("zh-Hans", changelog.locale)
        assertTrue(changelog.hasUserFacingChanges)
        assertEquals("cached", changelog.summaryStatus)
        assertFalse(changelog.summaryPending)
        assertTrue(changelog.truncated)
        assertTrue(changelog.autoPopupEnabled)
        assertEquals(2, changelog.cachedHighlights.size)
        assertEquals(7356, changelog.cachedHighlights[0].prNumber)
        assertEquals("toggle", changelog.cachedHighlights[0].tryIt?.action)
        assertEquals(false, changelog.cachedHighlights[0].tryIt?.enabled)
        assertEquals("open_settings", changelog.cachedHighlights[1].tryIt?.action)
        assertNull(changelog.cachedHighlights[1].tryIt?.enabled)
        assertEquals(5, changelog.changes.size)
        assertEquals("future_kind", changelog.changes.last().kind)

        val fallback = changelog.copy(summaryStatus = "fallback")
        assertTrue(fallback.cachedHighlights.isEmpty())

        val minimal = JsonCodec.decodeFromString<persona.core.contracts.api.HubChangelog>(
            """{"head_sha":"def999","highlights":null,"changes":null}""",
        )
        assertEquals("def999", minimal.headSha)
        assertTrue(minimal.highlights.isEmpty())
        assertTrue(minimal.changes.isEmpty())
        assertEquals("empty", minimal.summaryStatus)

        val pref = JsonCodec.decodeFromString<persona.core.contracts.api.HubChangelogPreference>(
            """{"auto_popup_enabled":false}""",
        )
        assertFalse(pref.autoPopupEnabled)
    }
}
