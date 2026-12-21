package persona.feature.settings

import java.io.File
import java.util.Base64
import kotlinx.serialization.json.*
import org.jsoup.Jsoup
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.*

class ExtensionWebBundleDocumentTest {
    private val theme = HtmlThemeTokens(false, "light", mapOf("--p-ink" to "black"))
    private val sdk = File("src/main/res/raw/extension_web_bundle.js").readText()
    private val payload = WebBundlePayload("digest", "revision", "ui/index.html", """
        <link rel="stylesheet" href="css/main.css"><main><img src="./chart.png"></main>
        <script type="module" src="js/app.js"></script><script src="./classic.js"></script>""",
        assets = mapOf("ui/css/chart.woff2" to "data:font/woff2;base64,d09GMgAAAAA=",
            "ui/chart.png" to "data:image/png;base64,iVBORw0KGgo=",
            "ui/js/data.json" to "data:application/json;base64," + Base64.getEncoder().encodeToString("""{"label":"</script>"}""".encodeToByteArray())),
        resources = WebBundleResources(
            scripts = mapOf("ui/js/app.js" to "import data from './data.json'; export { draw } from './chart.mjs';",
                "ui/js/chart.mjs" to "import './app.js'; export const draw = () => import('./app.js');",
                "ui/classic.js" to "document.title = '</script>';"),
            styles = mapOf("ui/css/main.css" to "@import './font.css'; main { filter:url(#shadow) }",
                "ui/css/font.css" to "@font-face { font-family:Chart; src:url(./chart.woff2) }")))

    private fun assemble(input: WebBundlePayload = payload, status: WebBundleStatus = bundleStatus(input)) =
        WebBundleAssembler(input).build(status, theme, sdk)

    @Test fun sharedPurePathContractAppliesInEverySubdirectory() {
        val path = "spec/fixtures/web-bundle-references.json"
        val root = generateSequence(File("").absoluteFile) { it.parentFile }.first { File(it, path).isFile }
        for (row in Json.parseToJsonElement(File(root, path).readText()).jsonArray) {
            val ref = row.jsonObject.getValue("ref").jsonPrimitive.content
            val expected = row.jsonObject.getValue("path").jsonPrimitive.contentOrNull
            assertEquals(ref, expected?.let { "ui/$it" }, runCatching { webBundlePath("ui/index.html", ref) }.getOrNull())
        }
    }

    @Test fun sealsTheGraphAndBootstrapsBeforeGuestCode() {
        val assembled = assemble()
        assertNotEquals(assembled.nonce, assemble().nonce)
        val doc = Jsoup.parse(assembled.html)
        val policy = doc.head().child(0).attr("content")
        assertEquals("utf-8", doc.select("meta[charset]").single().attr("charset"))
        for (directive in listOf("default-src", "frame-src", "connect-src", "worker-src", "base-uri", "form-action")) {
            assertTrue(policy.contains("$directive 'none'"))
        }
        val scripts = doc.select("script")
        assertEquals(3, scripts.size)
        assertTrue(scripts.first()!!.data().contains("module:ui/js/chart.mjs"))
        assertTrue(scripts.first()!!.data().contains("module:ui/js/data.json"))
        assertFalse(sdk.contains("persona.reply") || sdk.contains("persona.open") || sdk.contains("jsonrpc"))
        assertTrue(scripts[1].data().contains("module:ui/js/app.js"))
        assertTrue(doc.select("script[src],link").isEmpty())
        assertTrue(doc.select("img").attr("src") in assembled.assets)
        assertTrue(doc.head().html().contains("data:font/woff2;base64,"))
        assertTrue(doc.head().html().contains("url(#shadow)"))
    }

    @Test fun refusesUnsealedPathsMismatchedBytesAndCircularStylesEvenForOfficialPages() {
        for (html in listOf("<script src='missing.js'></script>", "<img src='https://example.com/i.png'>",
            "<script type=module>import '//example.com/app.js'</script>", "<script>import(variable)</script>",
            "<script>import('data:text/javascript,1')</script>", "<style>@import 'https://example.com/x.css';</style>",
            "<div style='background:url(../image.png)'></div>", "<link rel=stylesheet href='style.css?v=2'>")) {
            val input = payload.copy(html = html)
            assertTrue(html, runCatching { assemble(input, bundleStatus(input).copy(provenance = WebBundleSource.Official)) }.isFailure)
        }
        val original = bundleStatus(payload)
        assertTrue(runCatching { assemble(payload.copy(html = "changed"), original) }.isFailure)
        assertTrue(runCatching { assemble(payload.copy(revision = "changed"), original) }.isFailure)
        assertTrue(runCatching { assemble(payload, original.copy(files = original.files.dropLast(1))) }.isFailure)
        val loop = payload.copy(resources = payload.resources.copy(styles = mapOf("ui/css/main.css" to "@import 'main.css';")))
        assertTrue(runCatching { assemble(loop) }.isFailure)
    }

    @Test fun navigationIsRemovedAndOnlyTheInitialDocumentAndDeclaredAssetsCanLoad() {
        val doc = assemble(payload.copy(html = """<meta http-equiv=refresh content='0;url=https://example.com'><base href='/'>
            <iframe srcdoc='child'></iframe><a href='https://example.com' ping='external'>Open</a><link rel=prefetch href='external'>"""))
        assertTrue(Jsoup.parse(doc.html).select("[href], [ping], iframe, base, link, meta[http-equiv=refresh]").isEmpty())
        val gate = WebBundleRequests("initial", doc.assets)
        assertFalse(gate.allowed("data:text/html;base64,other", true))
        assertTrue(gate.allowed("data:text/html;base64,initial", true))
        assertFalse(gate.allowed("data:text/html;base64,initial", true))
        assertTrue(gate.allowed(doc.assets.first(), false))
        for (url in listOf("file:///local", "content://local", "data:image/png;base64,AA==", "https://example.com", "intent://open", "javascript:alert()")) {
            assertFalse(gate.allowed(url, false))
            assertFalse(gate.allowed(url, true))
        }
    }
}
