package persona.core.contracts.api

import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.JsonCodec

class ExtensionWebBundleContractTest {
    private fun status(actions: String) = JsonCodec.decodeFromString<WebBundleStatus>("""{
        "identity":{"extension_id":"notes","page_id":"page","manager":"work","install_id":"one"},
        "digest":"digest","page_revision":"revision","activation_id":"active","entry":"index.html",
        "tier":"privileged","publisher":"Studio","files":[],"action_contract":$actions
    }""")

    @Test fun verificationIsPartOfTheSealedContractAndAbsentOnOlderHubs() {
        val current = status("""{"allowed_actions":["open","copy"],"biometric_actions":["open"],
            "biometric_or_confirm_actions":["copy"]}""")
        assertEquals(listOf("open"), current.biometricActions)
        assertEquals(listOf("copy"), current.biometricOrConfirmActions)
        val legacy = status("""["open"]""")
        assertEquals(listOf("open"), legacy.actions.allowed)
        assertTrue(legacy.biometricActions.isEmpty() && legacy.biometricOrConfirmActions.isEmpty())
    }

    @Test fun protectedCopyDecodesAsAReferenceNotAsClipboardContent() {
        val result = JsonCodec.decodeFromString<WebBundleResult>("""{"protected_copy":{"ref":"opaque",
            "expires_at":"2026-01-01T00:00:30Z","clear_after_seconds":30,"label":"Code","toast":"Copied"}}""")
        assertEquals(WebBundleProtectedCopyRef("opaque", "2026-01-01T00:00:30Z", 30, "Code", "Copied"), result.protectedCopy)
        assertNull(JsonCodec.decodeFromString<WebBundleResult>("""{"toast":"Done"}""").protectedCopy)
    }
}
