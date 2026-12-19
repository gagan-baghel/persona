package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ExtensionMarketSettings
import persona.core.contracts.api.HubBackupEntriesResponse
import persona.core.contracts.api.HubBackupScopeResponse
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.api.MAX_EXTENSION_MIRROR_URL_LENGTH
import persona.core.contracts.api.validExtensionMirrorUrl

class HubOpsContractTest {

    @Test
    fun decodesHubUpdateStatusWithDevelopmentAndWorkingStates() {
        val raw = """
            {
              "version": "1.50.0",
              "build": 50,
              "channel": "dev",
              "source": "web-dev",
              "state": "applying_backup",
              "can_update": true,
              "development": {
                "configured": true,
                "branch": "main",
                "current_commit": "abcdef1234567890",
                "current_updated_at": "2026-12-03T10:00:00Z",
                "backup_directory": "/var/lib/persona/backups",
                "backup_default_directory": "/var/lib/persona/backups",
                "backup_directory_is_default": true,
                "backup_retain": 5,
                "builtin_quiesce": true
              },
              "backup": {
                "id": "snap-1",
                "retained": 3,
                "pruned": ["snap-old"]
              }
            }
        """.trimIndent()
        val status = JsonCodec.decodeFromString(HubUpdateStatus.serializer(), raw)
        assertEquals("web-dev", status.source)
        assertTrue(status.working)
        assertEquals("main", status.development?.branch)
        assertEquals(5, status.development?.backupRetain)
        assertEquals(true, status.development?.builtinQuiesce)
        assertEquals("snap-1", status.backup?.id)
        assertEquals(listOf("snap-old"), status.backup?.pruned)
    }

    @Test
    fun decodesBackupScopeAndLegacySnapshotResponses() {
        val scopeJson = """
            {
              "policy_version": 2,
              "path": "managers",
              "parent": "",
              "breadcrumbs": [{"name": "managers", "path": "managers"}],
              "entries": [
                {
                  "name": "assistant",
                  "path": "managers/assistant",
                  "kind": "dir",
                  "size": 4096,
                  "file_count": 3,
                  "included": true,
                  "hub_version_coupled": true,
                  "category": "state",
                  "purpose_key": "local_managers",
                  "purpose": "Local Manager configurations.",
                  "has_children": true,
                  "has_nested_exclusions": true
                }
              ]
            }
        """.trimIndent()
        val scope = JsonCodec.decodeFromString(HubBackupScopeResponse.serializer(), scopeJson)
        assertEquals(2, scope.policyVersion)
        assertEquals("managers", scope.path)
        assertEquals(1, scope.entries.size)
        assertTrue(scope.entries.first().hasNestedExclusions)

        val entriesJson = """
            {
              "path": "",
              "parent": "",
              "breadcrumbs": [],
              "entries": [],
              "backup": {
                "id": "legacy-1",
                "version": "1.49.0",
                "build": 49,
                "commit": "1234567890abcdef",
                "updated_at": "2026-12-01T08:00:00Z",
                "created_at": "2026-12-01T09:00:00Z"
              }
            }
        """.trimIndent()
        val entries = JsonCodec.decodeFromString(HubBackupEntriesResponse.serializer(), entriesJson)
        assertEquals("legacy-1", entries.backup.id)
        assertNull(entries.backup.policyVersion)
    }

    @Test
    fun validatesExtensionMirrorUrlsMatchingWebAndServerRules() {
        assertTrue(validExtensionMirrorUrl(""))
        assertTrue(validExtensionMirrorUrl("https://registry.example.com/persona"))
        assertTrue(validExtensionMirrorUrl("https://catalog.example.com/persona-extensions.json"))

        assertFalse(validExtensionMirrorUrl("http://registry.example.com/persona"))
        assertFalse(validExtensionMirrorUrl("https://user:pass@registry.example.com/persona"))
        assertFalse(validExtensionMirrorUrl("https://registry.example.com/persona?foo=bar"))
        assertFalse(validExtensionMirrorUrl("https://registry.example.com/persona#frag"))
        assertFalse(validExtensionMirrorUrl("https://registry.example.com/%2e%2e/secret"))
        assertFalse(validExtensionMirrorUrl("https://registry.example.com/a/../b"))
        assertFalse(validExtensionMirrorUrl("not-a-url"))
        assertFalse(validExtensionMirrorUrl("https://example.com/" + "a".repeat(MAX_EXTENSION_MIRROR_URL_LENGTH)))

        val encoded = JsonCodec.encodeToString(
            ExtensionMarketSettings.serializer(),
            ExtensionMarketSettings(
                registryMirror = "https://registry.example.com/persona",
                catalogMirror = "https://catalog.example.com/persona-extensions.json",
            ),
        )
        val decoded = JsonCodec.decodeFromString(ExtensionMarketSettings.serializer(), encoded)
        assertEquals("https://registry.example.com/persona", decoded.registryMirror)
        assertEquals("https://catalog.example.com/persona-extensions.json", decoded.catalogMirror)
    }
}
