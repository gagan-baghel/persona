package persona.feature.settings

import java.security.MessageDigest
import java.util.Base64
import java.util.UUID
import kotlinx.serialization.json.*
import org.jsoup.Jsoup
import org.jsoup.nodes.DataNode
import org.jsoup.nodes.Element
import persona.core.contracts.api.WebBundlePayload
import persona.core.contracts.api.WebBundleStatus
import persona.core.contracts.generated.WebBundleLimits

internal data class ExtensionWebBundleDocument(val html: String, val assets: Set<String>, val nonce: String)

private val pathSegment = Regex("[A-Za-z0-9._~-]*[A-Za-z0-9_~-]")

internal fun webBundlePath(base: String, reference: String): String {
    require(reference.length in 1..4096)
    val parts = reference.split('/').filterNot { it == "." }
    require(parts.isNotEmpty() && parts.all(pathSegment::matches))
    val path = base.take(base.lastIndexOf('/') + 1) + parts.joinToString("/")
    require(path.length <= 4096)
    return path
}

internal class WebBundleAssembler(private val payload: WebBundlePayload) {
    private val modules = linkedMapOf<String, String>()
    private val importing = mutableSetOf<String>()
    private var remaining = WebBundleLimits.PAYLOAD_BYTES_MOST

    private fun inline(text: String): String {
        remaining -= text.encodeToByteArray().size
        require(remaining >= 0)
        return text
    }

    private fun verify(status: WebBundleStatus) {
        require(status.enabled && status.digest == payload.digest && status.revision == payload.revision && status.entry == payload.entry)
        require(status.files.size in 1..WebBundleLimits.FILES_MOST)
        val files = status.files.associateBy { it.path }.toMutableMap()
        require(files.size == status.files.size)
        var budget = WebBundleLimits.PAGE_BYTES_MOST
        fun checkFile(path: String, bytes: ByteArray) {
            require(webBundlePath("", path) == path)
            val file = requireNotNull(files.remove(path))
            budget -= bytes.size
            require(budget >= 0 && file.bytes == bytes.size.toLong())
            require(MessageDigest.getInstance("SHA-256").digest(bytes).toHexString() == file.sha256)
        }
        require(payload.entry.substringAfterLast('.').lowercase() in setOf("html", "htm"))
        checkFile(payload.entry, payload.html.encodeToByteArray())
        payload.resources.scripts.forEach { (path, script) ->
            require(path.substringAfterLast('.').lowercase() in setOf("js", "mjs"))
            checkFile(path, script.encodeToByteArray())
        }
        payload.resources.styles.forEach { (path, css) ->
            require(path.endsWith(".css", true))
            checkFile(path, css.encodeToByteArray())
        }
        payload.assets.forEach { (path, data) ->
            val media = requireNotNull(mediaTypes[path.substringAfterLast('.').lowercase()])
            require(data.startsWith("data:$media;base64,"))
            val bytes = Base64.getDecoder().decode(data.substringAfter(','))
            checkFile(path, bytes)
            if (media == "application/json") {
                val _ = Json.parseToJsonElement(bytes.decodeToString(throwOnInvalidSequence = true))
            }
        }
    }

    private fun asset(base: String, ref: String): String {
        val data = payload.assets.getValue(webBundlePath(base, ref))
        require(!data.startsWith("data:application/json;"))
        return inline(data)
    }

    private fun sheet(path: String): String {
        require(importing.add(path))
        val style = css(path, inline(payload.resources.styles.getValue(path)))
        importing.remove(path)
        return style
    }

    private fun css(path: String, source: String): String = cssReference.replace(source) { match ->
        val (import, url, invalid) = match.destructured
        require(invalid.isEmpty())
        when {
            import.isNotEmpty() -> sheet(webBundlePath(path, import))
            url.startsWith('#') -> match.value
            else -> "url(\"${asset(path, url)}\")"
        }
    }

    private fun module(path: String, nativeJson: Boolean = false): String {
        val key = if (nativeJson) "json:$path" else "module:$path"
        if (key in modules) return key
        modules[key] = ""
        modules[key] = if (path.endsWith(".json", true)) {
            val data = Base64.getDecoder().decode(payload.assets.getValue(path).substringAfter(',')).decodeToString()
            if (nativeJson) data else "export default JSON.parse(${JsonPrimitive(data)})"
        } else script(path, payload.resources.scripts.getValue(path))
        return key
    }

    private fun script(path: String, source: String): String = scriptReference.replace(source) { match ->
        val prefix = match.groups[1]?.value
        if (prefix == null) {
            require(match.groups[3] == null)
            match.value
        } else {
            val ref = match.groupValues[2]
            val end = match.range.last + 1
            if ('(' in prefix) require(dynamicEnd.matchesAt(source, end))
            val file = webBundlePath(path, ref)
            val nativeJson = file.endsWith(".json", true) && attributes.matchesAt(source, end)
            prefix + JsonPrimitive(module(file, nativeJson))
        }
    }

    fun build(status: WebBundleStatus, theme: HtmlThemeTokens, bootstrap: String): ExtensionWebBundleDocument {
        verify(status)
        val entry = payload.entry
        val document = Jsoup.parse(payload.html)
        document.outputSettings().prettyPrint(false)
        document.select("base,meta[http-equiv],meta[charset],iframe,frame,frameset,object,embed,script[type=importmap],noscript,template").remove()
        val scriptNonce = UUID.randomUUID().toString()
        for (node in document.allElements.toList()) {
            for (name in listOf("ping", "srcset", "action", "formaction", "poster", "background", "srcdoc", "target", "nonce")) node.removeAttr(name)
            if (node.hasAttr("style")) node.attr("style", css(entry, node.attr("style")))
            when (node.normalName()) {
                "link" -> if (node.attr("rel").equals("stylesheet", true)) {
                    val text = sheet(webBundlePath(entry, node.attr("href")))
                    node.replaceWith(Element("style").appendChild(DataNode(escapeEnd(text, "style"))))
                } else node.remove()
                "style" -> node.replaceData(escapeEnd(css(entry, node.data()), "style"))
                "script" -> {
                    val file = if (node.hasAttr("src")) webBundlePath(entry, node.attr("src")) else null
                    val isModule = node.attr("type").equals("module", true)
                    val code = when {
                        file != null && isModule -> "import ${JsonPrimitive(module(file))};"
                        file != null -> script(file, inline(payload.resources.scripts.getValue(file)))
                        node.attr("type").equals("application/json", true) -> node.data()
                        else -> script(entry, node.data())
                    }
                    node.removeAttr("src").attr("nonce", scriptNonce)
                    node.replaceData(escapeEnd(code, "script"))
                    if (file != null && !isModule && node.hasAttr("defer")) document.body().appendChild(node)
                }
                else -> for (name in listOf("src", "href", "xlink:href")) {
                    if (!node.hasAttr(name)) continue
                    val ref = node.attr(name)
                    if (node.normalName() in setOf("a", "area")) node.removeAttr(name)
                    else if (!ref.startsWith('#')) node.attr(name, asset(entry, ref))
                }
            }
        }
        val nonce = UUID.randomUUID().toString()
        val config = buildJsonObject {
            put("nonce", nonce)
            put("theme", theme.toJsonObject())
            put("modules", JsonObject(modules.mapValues { JsonPrimitive(it.value) }))
        }.toString().replace("<", "\\u003c")
        val policy = "default-src 'none'; script-src 'nonce-$scriptNonce' blob:; style-src 'unsafe-inline'; " +
            "img-src data:; font-src data:; connect-src 'none'; frame-src 'none'; child-src 'none'; worker-src 'none'; " +
            "object-src 'none'; media-src 'none'; base-uri 'none'; form-action 'none'"
        document.head().prepend("""<meta http-equiv="Content-Security-Policy" content="$policy"><meta charset="utf-8"><meta name="referrer" content="no-referrer"><meta http-equiv="x-dns-prefetch-control" content="off"><meta name="viewport" content="width=device-width, initial-scale=1">${theme.toCssStyleBlock()}<script nonce="$scriptNonce">$bootstrap($config);</script>""")
        val html = document.outerHtml()
        require(html.encodeToByteArray().size <= WebBundleLimits.PAYLOAD_BYTES_MOST)
        return ExtensionWebBundleDocument(html, payload.assets.values.filterNot { it.startsWith("data:application/json;") }.toSet(), nonce)
    }

    private fun Element.replaceData(text: String) = empty().appendChild(DataNode(text))
    private fun escapeEnd(text: String, tag: String) = Regex("</$tag", RegexOption.IGNORE_CASE).replace(text) { "<\\/" + it.value.drop(2) }

    private companion object {
        val mediaTypes = mapOf("jpg" to "image/jpeg", "jpeg" to "image/jpeg", "webp" to "image/webp", "png" to "image/png",
            "gif" to "image/gif", "avif" to "image/avif", "svg" to "image/svg+xml", "woff" to "font/woff", "woff2" to "font/woff2", "json" to "application/json")
        val cssReference = Regex("""@import\s+(?:url\(\s*)?['"]?([^'"()\s;]+)['"]?\s*\)?\s*;|url\(\s*['"]?([^'"()\s]+)['"]?\s*\)|(@import\b|url\s*\(|image-set\s*\()""", RegexOption.IGNORE_CASE)
        val scriptReference = Regex("""//[^\r\n]*|/\*[\s\S]*?\*/|"(?:[^"\\]++|\\.)*+"|'(?:[^'\\]++|\\.)*+'|`(?:[^`\\]++|\\.)*+`|(\b(?:import\s*(?:\(\s*)?|from\s*))['"]([^'"]*)['"]|(\bimport\s*\()""")
        val dynamicEnd = Regex("""\s*[,)]""")
        val attributes = Regex("""\s*(?:(?:with|assert)\s*\{|,\s*\{)""")
    }
}
