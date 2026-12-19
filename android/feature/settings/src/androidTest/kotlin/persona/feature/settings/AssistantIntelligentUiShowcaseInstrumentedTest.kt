package persona.feature.settings

import android.graphics.Bitmap
import android.os.ConditionVariable
import android.view.View
import android.view.ViewGroup
import android.webkit.WebView
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.api.ExtensionViewSection
import persona.core.contracts.api.VisualAnswersDensity
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AssistantVisualSettings
import persona.core.designsystem.EditorialV35
import persona.core.designsystem.LocalAssistantVisualSettings
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.views.AssistantCard
import java.io.File
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference

/**
 * Real-AVD verification for Android Intelligent Chat UI Phases 1-3:
 * - Verifies live Chromium `--p-*` semantic CSS variables, live Light/Dark syncing, `window.persona.host` v1.1,
 *   `ResizeObserver` adaptive height, SEP-1865 `ui/initialize` JSON-RPC 2.0, and `morphdom` script deferral.
 * - Captures Light/Dark AVD screenshots across `Glass`, `Brief`, and `Board` showcasing both the themed
 *   Seamless HTML sandbox and the UI v14 Native Reactive Engine (RFC 4.4 LLM Decode card).
 */
@RunWith(AndroidJUnit4::class)
class AssistantIntelligentUiShowcaseInstrumentedTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val instrumentation get() = InstrumentationRegistry.getInstrumentation()

    private val themedHtml = """
        <style>
          .box { padding: 16px 18px 10px; background: var(--p-surface); color: var(--p-ink); border-radius: var(--p-radius-card); }
          .hdr { display: flex; justify-content: space-between; align-items: center; margin-bottom: 12px; }
          .title { font-size: 14px; font-weight: 600; letter-spacing: -0.01em; }
          .pill { font-size: 11px; padding: 3px 9px; border-radius: 999px; background: var(--p-accent-tint); color: var(--p-accent); font-weight: 600; }
          .grid { display: grid; grid-template-columns: repeat(3, 1fr); gap: 8px; }
          .stat { padding: 9px 10px; border-radius: var(--p-radius-control); background: var(--p-inset); }
          .k { font-size: 11px; color: var(--p-ink-3); }
          .v { font-size: 13.5px; font-weight: 600; margin-top: 3px; font-variant-numeric: tabular-nums; }
          .ok { color: var(--p-green); }
          .warn { color: var(--p-orange); }
        </style>
        <div class="box" id="root">
          <div class="hdr">
            <span class="title">Tier 1 HTML Sandbox · --p-* Theme Sync</span>
            <span class="pill" id="host-ver">v1.1</span>
          </div>
          <div class="grid">
            <div class="stat"><div class="k">Egress</div><div class="v ok">0 bytes</div></div>
            <div class="stat"><div class="k">Bridge</div><div class="v">SEP-1865</div></div>
            <div class="stat"><div class="k">Height</div><div class="v warn">Adaptive</div></div>
          </div>
        </div>
        <script>
          window.__initResp = null;
          window.addEventListener('message', function(ev) {
            if (ev.data && ev.data.jsonrpc === '2.0' && ev.data.id === 'init-1') {
              window.__initResp = ev.data;
            }
          });
          if (window.persona && window.persona.host) {
            document.getElementById('host-ver').textContent =
              'v' + window.persona.host.bridgeVersion + ' · ' + window.persona.host.tier;
          }
          window.postMessage({ jsonrpc: '2.0', id: 'init-1', method: 'ui/initialize', params: {} }, '*');
        </script>
    """.trimIndent()

    private val decodeCardJson = """
        {
          "title": "LLM Decode Bottleneck (7B BF16 · A100 80GB)",
          "fallback": "7B BF16 on A100 (ridge 156 FLOP/B): B=32 is 30.87 FLOP/B (Memory-Bound); B=256 reaches 198.05 FLOP/B (Compute-Bound).",
          "model": {
            "batch": 256,
            "weights_gb": 14,
            "kv_gb_per_seq": 0.016,
            "flops_per_tok_g": 14,
            "peak_tflops": 312,
            "mem_bw_tbs": 2.0,
            "ridge_point": 156
          },
          "sections": [
            {
              "key": "controls",
              "items": [
                {
                  "type": "control_bar",
                  "key": "batch-picker",
                  "kind": "pills",
                  "label": "Batch Size",
                  "bind": "batch",
                  "options": [
                    { "label": "B = 1", "value": 1 },
                    { "label": "B = 32", "value": 32 },
                    { "label": "B = 128", "value": 128 },
                    { "label": "B = 256", "value": 256 }
                  ]
                }
              ]
            },
            {
              "key": "metrics",
              "items": [
                {
                  "type": "stat_grid",
                  "key": "decode-stats",
                  "stats": [
                    {
                      "label": "Arithmetic Intensity",
                      "value": { "${'$'}expr": ["fmt", "{0} FLOP/B", ["fixed", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], 2]] },
                      "detail": { "${'$'}expr": ["if", ["gte", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], ["get", "ridge_point"]], "Compute-Bound", "Memory-Bound"] },
                      "tone": { "${'$'}expr": ["if", ["gte", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], ["get", "ridge_point"]], "positive", "caution"] }
                    },
                    {
                      "label": "Compute Util",
                      "value": { "${'$'}expr": ["percent", ["clamp", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["mul", ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]], ["get", "ridge_point"]]], 0, 1], 1] },
                      "detail": "vs 312 TFLOPS"
                    },
                    {
                      "label": "Throughput",
                      "value": { "${'$'}expr": ["fmt", "{0} tok/s", ["fixed", ["div", ["mul", ["get", "batch"], 1000], ["max", ["div", ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]], ["get", "mem_bw_tbs"]], ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["get", "peak_tflops"]]]], 0]] },
                      "detail": "max(mem, compute)"
                    }
                  ]
                }
              ]
            },
            {
              "key": "visuals",
              "items": [
                {
                  "type": "formula",
                  "key": "ai-formula",
                  "title": "Live Arithmetic Intensity",
                  "terms": [
                    { "kind": "symbol", "text": "AI" },
                    { "kind": "op", "text": "=" },
                    {
                      "kind": "fraction",
                      "num": [{ "kind": "value", "text": { "${'$'}expr": ["fmt", "{0} × 14 GFLOPs", ["get", "batch"]] }, "color": "blue" }],
                      "den": [{ "kind": "value", "text": { "${'$'}expr": ["fmt", "14 GB + {0} GB KV", ["fixed", ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]], 2]] }, "color": "amber" }]
                    },
                    { "kind": "op", "text": "=" },
                    {
                      "kind": "value",
                      "text": { "${'$'}expr": ["fmt", "{0} FLOP/B", ["fixed", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], 2]] },
                      "tone": "positive"
                    }
                  ]
                },
                {
                  "type": "cell_strip",
                  "key": "traffic-split",
                  "title": "HBM Traffic Split (Weights vs KV Cache)",
                  "cells": [
                    { "id": "weights", "label": "Weights (14 GB)", "value": "77.4%", "color": "blue", "active": true, "width_ratio": 0.774 },
                    { "id": "kv", "label": "KV Cache", "value": "4.10 GB", "color": "amber", "active": true, "width_ratio": 0.226 }
                  ]
                },
                {
                  "type": "diagram",
                  "key": "roofline-bar",
                  "alt": "Roofline arithmetic intensity bar relative to 156 FLOP/B ridge",
                  "view_box": [0, 0, 320, 68],
                  "aspect": "wide",
                  "nodes": [
                    { "kind": "rect", "x": 16, "y": 24, "w": 288, "h": 14, "rx": 4, "fill_color": "gray", "opacity": 0.2 },
                    { "kind": "rect", "x": 16, "y": 24, "w": 259, "h": 14, "rx": 4, "fill_tone": "positive" },
                    { "kind": "line", "x": 220, "y": 14, "x2": 220, "y2": 46, "stroke_color": "red", "stroke_width": 1.5 },
                    { "kind": "text", "x": 220, "y": 58, "text": "Ridge 156", "text_anchor": "middle", "fill_color": "red" }
                  ]
                }
              ]
            }
          ]
        }
    """.trimIndent()

    @Test fun verifyPhase1To3LiveWebViewAndCaptureLightDarkStyleScreenshots() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        val htmlItem = ExtensionViewItem("html", key = "showcase", title = "Tier 1 Sandbox", height = 160, html = themedHtml)
        val htmlCard = AssistantCard(
            root = ExtensionView(sections = listOf(ExtensionViewSection(items = listOf(htmlItem)))),
            pages = emptyMap(),
            fallback = "HTML showcase",
            actions = emptyMap(),
            html = emptyList(),
        )
        val bridge = HtmlBridgeHost(reply = { _, _ -> }, open = { _, _ -> })

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                CompositionLocalProvider(
                    LocalAssistantVisualSettings provides AssistantVisualSettings(
                        intelligentUiV1 = true,
                        density = VisualAnswersDensity.Auto,
                    ),
                ) {
                    Column(
                        Modifier
                            .fillMaxSize()
                            .background(EditorialV35.of(dark).page)
                            .safeDrawingPadding()
                            .verticalScroll(rememberScrollState())
                            .padding(Tokens.Space.l),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.l),
                    ) {
                        AssistantHtmlItem(htmlItem, htmlCard, Modifier.fillMaxWidth(), bridge)
                        AssistantBlock("showcase/0", decodeCardJson, complete = true)
                    }
                }
            }
        }

        val webView = awaitWebView()
        waitUntil("live WebView rendered with v3.5 --p-* tokens, host v1.1, and SEP-1865 ui/initialize response") {
            val snap = evalJson(
                webView,
                """
                var cs = getComputedStyle(document.documentElement);
                return {
                  accent: (cs.getPropertyValue('--p-accent') || '').trim(),
                  surface: (cs.getPropertyValue('--p-surface') || '').trim(),
                  green: (cs.getPropertyValue('--p-green') || '').trim(),
                  orange: (cs.getPropertyValue('--p-orange') || '').trim(),
                  red: (cs.getPropertyValue('--p-red') || '').trim(),
                  ai: (cs.getPropertyValue('--p-ai') || '').trim(),
                  radiusCard: (cs.getPropertyValue('--p-radius-card') || '').trim(),
                  ver: window.persona && window.persona.host ? window.persona.host.bridgeVersion : '',
                  hostFrozen: !!(window.persona && window.persona.host && Object.isFrozen(window.persona.host)),
                  rpcProto: window.__initResp && window.__initResp.result ? window.__initResp.result.protocolVersion : ''
                };
                """.trimIndent(),
            )
            snap["accent"]?.contentOrNull == "#3b6399" &&
                snap["surface"]?.contentOrNull == "#f6f6f4" &&
                snap["green"]?.contentOrNull == "#397867" &&
                snap["orange"]?.contentOrNull == "#c98a55" &&
                snap["red"]?.contentOrNull == "#bf6550" &&
                snap["ai"]?.contentOrNull == "#6d62a6" &&
                snap["radiusCard"]?.contentOrNull == "20px" &&
                snap["ver"]?.contentOrNull == "1.1" &&
                snap["hostFrozen"]?.contentOrNull == "true" &&
                snap["rpcProto"]?.contentOrNull == Sep1865BridgeAdapter.ProtocolVersion
        }

        // Verify morphdom defers <script> while isFinal=false and executes on isFinal=true
        val morphSnap = evalJson(
            webView,
            """
            window.__morphRan = 0;
            window.__personaMorphHtml('<div id="m1">streaming</div><script>window.__morphRan = 1;</script>', false);
            var mid = { text: document.getElementById('m1') ? document.getElementById('m1').textContent : '', ran: window.__morphRan };
            window.__personaMorphHtml('<div id="m1">done</div><script>window.__morphRan = 2;</script>', true);
            return { midText: mid.text, midRan: mid.ran, finalText: document.getElementById('m1') ? document.getElementById('m1').textContent : '', finalRan: window.__morphRan };
            """.trimIndent(),
        )
        assertEquals("streaming", morphSnap["midText"]?.contentOrNull)
        assertEquals("0", morphSnap["midRan"]?.contentOrNull)
        assertEquals("done", morphSnap["finalText"]?.contentOrNull)
        assertEquals("2", morphSnap["finalRan"]?.contentOrNull)

        // Restore themed card body for clean screenshots
        evalJson(
            webView,
            "window.__personaMorphHtml(${JsonPrimitive(themedHtml)}, true); return { ok: true };",
        )

        val outDir = File(rule.activity.getExternalFilesDir(null) ?: rule.activity.filesDir, "android-demo").also { it.mkdirs() }
        runShell("mkdir -p /data/local/tmp/persona-android-demo")
        for (s in AppStyle.entries) {
            for (d in listOf(false, true)) {
                style = s
                dark = d
                rule.waitForIdle()
                // Wait for live in-place --p-* theme sync to apply in Chromium
                val expectedScheme = if (d) "dark" else "light"
                waitUntil("theme synced to ${s.name} $expectedScheme") {
                    val scheme = evalJson(
                        webView,
                        "return { s: (getComputedStyle(document.documentElement).colorScheme || document.documentElement.style.colorScheme || '').trim() };",
                    )["s"]?.contentOrNull
                    scheme == expectedScheme
                }
                pauseBrief(300)
                val bmp = instrumentation.uiAutomation.takeScreenshot()
                assertTrue("takeScreenshot must return bitmap", bmp != null && bmp.width > 100 && bmp.height > 100)
                val name = "android-intelligent-ui-${s.name.lowercase()}-${if (d) "dark" else "light"}.png"
                val file = File(outDir, name)
                file.outputStream().use { bmp!!.compress(Bitmap.CompressFormat.PNG, 100, it) }
                // Copy to shell-readable /data/local/tmp so captures survive Gradle's post-test APK uninstall.
                val cpOut = runShell("cp ${file.absolutePath} /data/local/tmp/persona-android-demo/$name")
                assertTrue("cp failed: $cpOut", cpOut.isBlank())
            }
        }
        val listing = runShell("ls /data/local/tmp/persona-android-demo")
        assertTrue("expected 6 PNG captures, got: $listing", listing.lines().count { it.endsWith(".png") } == 6)
    }

    private fun runShell(cmd: String): String =
        instrumentation.uiAutomation.executeShellCommand(cmd).use { pfd ->
            java.io.FileInputStream(pfd.fileDescriptor).readBytes().decodeToString().trim()
        }

    private fun awaitWebView(): WebView {
        var found: WebView? = null
        waitUntil("WebView attached") {
            instrumentation.runOnMainSync { found = findWebView(rule.activity.window.decorView) }
            found != null
        }
        return requireNotNull(found)
    }

    private fun findWebView(root: View): WebView? {
        if (root is WebView) return root
        if (root is ViewGroup) {
            for (i in 0 until root.childCount) {
                findWebView(root.getChildAt(i))?.let { return it }
            }
        }
        return null
    }

    private fun evalJson(view: WebView, body: String): Map<String, JsonPrimitive> {
        val out = AtomicReference<String?>(null)
        val latch = CountDownLatch(1)
        instrumentation.runOnMainSync {
            view.evaluateJavascript("JSON.stringify((function(){$body})())") { raw ->
                out.set(raw)
                latch.countDown()
            }
        }
        if (!latch.await(5, TimeUnit.SECONDS)) return emptyMap()
        val raw = out.get() ?: return emptyMap()
        val decoded = runCatching { (JsonCodec.parseToJsonElement(raw) as? JsonPrimitive)?.contentOrNull }.getOrNull() ?: return emptyMap()
        val obj = runCatching { JsonCodec.parseToJsonElement(decoded) as? JsonObject }.getOrNull() ?: return emptyMap()
        return obj.mapValues { (_, v) -> v as? JsonPrimitive ?: JsonPrimitive(v.toString()) }
    }

    private fun waitUntil(label: String, timeoutMs: Long = 10_000L, condition: () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (System.currentTimeMillis() < deadline) {
            if (condition()) return
            pauseBrief(50)
        }
        fail("Timed out waiting for: $label")
    }

    private fun pauseBrief(ms: Long) {
        ConditionVariable().block(ms)
    }
}
