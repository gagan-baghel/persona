package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.CapabilityScopeUnverifiedException
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.supportsCapabilitiesCatalog
import persona.core.contracts.api.verifyAndNormalizeCapabilityCatalog
import persona.core.contracts.api.verifyAndNormalizeCapabilityDetail
import persona.core.contracts.generated.CapabilityAvailabilityReason
import persona.core.contracts.generated.CapabilityCatalog
import persona.core.contracts.generated.CapabilityDetail
import persona.core.contracts.generated.CapabilityKind
import persona.core.contracts.generated.CapabilityOrigin
import persona.core.contracts.generated.CapabilityRelationshipIssue
import persona.core.contracts.generated.CapabilitySectionEdit
import persona.core.contracts.generated.CapabilitySectionKind
import persona.core.contracts.generated.CapabilityState
import persona.core.contracts.generated.CapabilityTier
import persona.core.contracts.generated.IntegrationCategoryID

class CapabilitiesCatalogContractTest {
    @Test
    fun managerRosterNegotiatesCapabilitiesCatalogPerManager() {
        val roster = JsonCodec.decodeFromString(
            ManagerRoster.serializer(),
            """
            {
              "default": "assistant",
              "managers": [
                {"id": "assistant", "name": "Home", "online": true, "default": true, "capabilities_catalog_v1": true},
                {"id": "work", "name": "Work", "online": true, "capabilities_catalog_v1": false},
                {"id": "legacy", "name": "Legacy", "online": true}
              ]
            }
            """.trimIndent(),
        )
        assertTrue(roster.supportsCapabilitiesCatalog("assistant"))
        assertFalse(roster.supportsCapabilitiesCatalog("work"))
        assertFalse(roster.supportsCapabilitiesCatalog("legacy"))
        assertFalse(roster.supportsCapabilitiesCatalog("missing"))
        assertFalse((null as ManagerRoster?).supportsCapabilitiesCatalog("assistant"))
        assertFalse((null as HubManager?).supportsCapabilitiesCatalog())
    }

    @Test
    fun decodesUnknownKindOriginTierStateReasonAndCustomCategoriesTolerantly() {
        val raw = """
            {
              "categories": [
                {"id": "future-notes", "label": "Future Notes", "order": 10, "count": 1, "icon": "mystery_icon"},
                {"id": "data", "label": "Services & Data", "order": 1, "count": 1, "icon": "archive"},
                {"id": "channels", "label": "Channels", "order": 0, "count": 0, "icon": "channels"}
              ],
              "items": [
                {
                  "ref": {"manager": "m-new", "kind": "future_widget", "id": "w-1"},
                  "name": "Future Widget",
                  "origin": "future_origin",
                  "categories": ["future-notes", "data", "future-notes"],
                  "tier": "experimental",
                  "availability": {"state": "warming", "reason": "warming_cache"},
                  "relationship_issue": "future_issue",
                  "future_ignored_field": true
                }
              ],
              "total": 1
            }
        """.trimIndent()

        val decoded = JsonCodec.decodeFromString(CapabilityCatalog.serializer(), raw)
        val normalized = verifyAndNormalizeCapabilityCatalog(decoded, "m-new")

        // Categories are sorted by order, preserving unknown slugs and unknown icons.
        assertEquals(
            listOf("channels", "data", "future-notes"),
            normalized.categories.map { it.id.raw },
        )
        assertEquals("mystery_icon", normalized.categories.last().icon)

        val item = normalized.items.single()
        assertEquals(CapabilityKind.Unknown("future_widget"), item.ref.kind)
        assertEquals(CapabilityOrigin.Unknown("future_origin"), item.origin)
        assertEquals(CapabilityTier.Unknown("experimental"), item.tier)
        assertEquals(CapabilityState.Unknown("warming"), item.availability.state)
        assertEquals(CapabilityAvailabilityReason.Unknown("warming_cache"), item.availability.reason)
        assertEquals(CapabilityRelationshipIssue.Unknown("future_issue"), item.relationshipIssue)
        // Duplicate category slugs are deduplicated while preserving primary-first order.
        assertEquals(
            listOf(IntegrationCategoryID("future-notes"), IntegrationCategoryID("data")),
            item.categories,
        )
    }

    @Test
    fun rejectsForeignManagerInCatalogAndDetail() {
        val foreignCatalog = JsonCodec.decodeFromString(
            CapabilityCatalog.serializer(),
            """
            {
              "categories": [],
              "items": [
                {
                  "ref": {"manager": "m-other", "kind": "builtin_module", "id": "briefing"},
                  "name": "Daily Briefing",
                  "origin": "builtin_module",
                  "categories": ["apps"],
                  "tier": "featured",
                  "availability": {"state": "available"}
                }
              ],
              "total": 1
            }
            """.trimIndent(),
        )
        val catalogErr = runCatching {
            verifyAndNormalizeCapabilityCatalog(foreignCatalog, "m-expected")
        }.exceptionOrNull()
        assertTrue(catalogErr is CapabilityScopeUnverifiedException)

        val foreignDetail = JsonCodec.decodeFromString(
            CapabilityDetail.serializer(),
            """
            {
              "item": {
                "ref": {"manager": "m-expected", "kind": "extension", "id": "notes"},
                "name": "Notes",
                "origin": "installed_extension",
                "categories": ["data"],
                "tier": "featured",
                "availability": {"state": "available"}
              },
              "sections": [
                {
                  "kind": "future_section",
                  "ref": {"manager": "m-other", "kind": "connector", "id": "notes-conn"},
                  "availability": {"state": "available"},
                  "edit": "future_edit"
                }
              ]
            }
            """.trimIndent(),
        )
        assertEquals(CapabilitySectionKind.Unknown("future_section"), foreignDetail.sections.single().kind)
        assertEquals(CapabilitySectionEdit.Unknown("future_edit"), foreignDetail.sections.single().edit)
        val detailErr = runCatching {
            verifyAndNormalizeCapabilityDetail(foreignDetail, "m-expected", "extension", "notes")
        }.exceptionOrNull()
        assertTrue(detailErr is CapabilityScopeUnverifiedException)

        val mismatchedTarget = JsonCodec.decodeFromString(
            CapabilityDetail.serializer(),
            """
            {
              "item": {
                "ref": {"manager": "m-expected", "kind": "builtin_module", "id": "health"},
                "name": "Health",
                "origin": "builtin_module",
                "categories": ["apps"],
                "tier": "featured",
                "availability": {"state": "module_off"}
              },
              "sections": []
            }
            """.trimIndent(),
        )
        val mismatchErr = runCatching {
            verifyAndNormalizeCapabilityDetail(mismatchedTarget, "m-expected", "builtin_module", "briefing")
        }.exceptionOrNull()
        assertTrue(mismatchErr is CapabilityScopeUnverifiedException)
    }
}
