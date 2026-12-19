package persona.feature.settings

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Throttles streaming HTML fragments to a 50-100 ms window (RFC Section 5.2) before applying
 * minimal DOM diffing (`morphdom`) inside Android's Tier 1 isolated WebView.
 *
 * During streaming (`isFinal = false`), `<script>` nodes are stripped and deferred; only `<style>`
 * and structural DOM nodes are morphed to preserve focus, scroll position, and eliminate flicker.
 * Once `finalize()` runs (`isFinal = true`), the final DOM diff applies and scripts hydrate cleanly.
 */
internal class StreamingHtmlThrottler(
    private val scope: CoroutineScope,
    private val windowMs: Long = DefaultWindowMs,
    private val clockMs: () -> Long = System::currentTimeMillis,
    private val onDispatch: (html: String, isFinal: Boolean) -> Unit,
) {
    init {
        require(windowMs in MinWindowMs..MaxWindowMs) {
            "morphdom throttle window must be in $MinWindowMs..$MaxWindowMs ms"
        }
    }

    private var lastDispatchAt = 0L
    private var pendingHtml: String? = null
    private var pendingJob: Job? = null
    private var finalized = false

    @Synchronized
    fun submit(html: String) {
        if (finalized) return
        val now = clockMs()
        val elapsed = now - lastDispatchAt
        if (lastDispatchAt == 0L || elapsed >= windowMs) {
            pendingJob?.cancel()
            pendingJob = null
            pendingHtml = null
            lastDispatchAt = now
            onDispatch(html, false)
        } else {
            pendingHtml = html
            if (pendingJob?.isActive != true) {
                val wait = (windowMs - elapsed).coerceAtLeast(1L)
                pendingJob = scope.launch {
                    delay(wait)
                    flushPending()
                }
            }
        }
    }

    @Synchronized
    fun finalize(finalHtml: String) {
        if (finalized) return
        finalized = true
        pendingJob?.cancel()
        pendingJob = null
        pendingHtml = null
        lastDispatchAt = clockMs()
        onDispatch(finalHtml, true)
    }

    @Synchronized
    fun cancel() {
        pendingJob?.cancel()
        pendingJob = null
        pendingHtml = null
    }

    @Synchronized
    private fun flushPending() {
        if (finalized) return
        val html = pendingHtml ?: return
        pendingHtml = null
        pendingJob = null
        lastDispatchAt = clockMs()
        onDispatch(html, false)
    }

    companion object {
        const val MinWindowMs = 50L
        const val MaxWindowMs = 100L
        const val DefaultWindowMs = 75L

        /**
         * Self-contained, offline `morphdom`-style minimal DOM differ injected into the sandbox head
         * when streaming HTML is active. Zero external dependencies, strips `<script>` until `isFinal`,
         * preserves active element focus and scroll state across incremental diffs.
         */
        const val MorphDomRuntimeJs: String =
            "(function(){" +
                "function morphAttrs(f,t){" +
                "var fa=f.attributes,ta=t.attributes,i,a;" +
                "for(i=fa.length-1;i>=0;i--){a=fa[i];if(!t.hasAttribute(a.name))f.removeAttribute(a.name);}" +
                "for(i=0;i<ta.length;i++){a=ta[i];if(f.getAttribute(a.name)!==a.value)f.setAttribute(a.name,a.value);}" +
                "}" +
                "function morphChildren(f,t){" +
                "var fc=f.firstChild,tc=t.firstChild,nf,nt;" +
                "while(tc){" +
                "nt=tc.nextSibling;" +
                "if(!fc){f.appendChild(tc);tc=nt;continue;}" +
                "nf=fc.nextSibling;" +
                "if(fc.nodeType===tc.nodeType&&fc.nodeName===tc.nodeName){" +
                "if(fc.nodeType===3||fc.nodeType===8){if(fc.nodeValue!==tc.nodeValue)fc.nodeValue=tc.nodeValue;}" +
                "else if(fc.nodeType===1){morphAttrs(fc,tc);if(fc.tagName==='INPUT'||fc.tagName==='TEXTAREA'){if(document.activeElement!==fc&&fc.value!==tc.value)fc.value=tc.value;}else{morphChildren(fc,tc);}}" +
                "}else{f.replaceChild(tc,fc);}" +
                "fc=nf;tc=nt;" +
                "}" +
                "while(fc){nf=fc.nextSibling;f.removeChild(fc);fc=nf;}" +
                "}" +
                "window.__personaMorphHtml=function(html,isFinal){" +
                "var tpl=document.createElement('template');tpl.innerHTML=String(html||'');" +
                "var scripts=[];" +
                "var found=tpl.content.querySelectorAll('script');" +
                "for(var i=0;i<found.length;i++){var sc=found[i];if(isFinal)scripts.push(sc.textContent||'');sc.parentNode&&sc.parentNode.removeChild(sc);}" +
                "if(document.body){morphChildren(document.body,tpl.content);}" +
                "if(isFinal){for(var j=0;j<scripts.length;j++){var ns=document.createElement('script');ns.textContent=scripts[j];document.body&&document.body.appendChild(ns);}}" +
                "};" +
                "})();"

        /** Build JS call to morph a streamed HTML chunk in-place inside a mounted WebView. */
        fun morphCallScript(html: String, isFinal: Boolean): String {
            val escaped = html
                .replace("\\", "\\\\")
                .replace("'", "\\'")
                .replace("\n", "\\n")
                .replace("\r", "\\r")
                .replace("<", "\\u003c")
                .replace(">", "\\u003e")
            return "(function(){if(typeof window.__personaMorphHtml==='function'){window.__personaMorphHtml('$escaped',${if (isFinal) "true" else "false"});}})();"
        }
    }
}
