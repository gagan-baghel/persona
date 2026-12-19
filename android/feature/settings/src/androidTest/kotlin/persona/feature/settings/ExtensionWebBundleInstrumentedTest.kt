package persona.feature.settings

import android.webkit.WebView
import androidx.activity.ComponentActivity
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.net.InetAddress
import java.net.ServerSocket
import java.net.SocketTimeoutException
import java.util.Base64
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import persona.core.contracts.api.WebBundlePayload
import persona.core.contracts.api.WebBundleResources

@RunWith(AndroidJUnit4::class)
class ExtensionWebBundleInstrumentedTest {
    @Test fun offlineDomModulesBridgeAndLiveTheme() {
        ServerSocket(0, 8, InetAddress.getByName("127.0.0.1")).use { observer ->
            val target = "http://127.0.0.1:${observer.localPort}/blocked"
            val json = Base64.getEncoder().encodeToString("{\"value\":42}".encodeToByteArray())
            val payload = WebBundlePayload("digest", "revision", "index.html", """
                <link rel="stylesheet" href="main.css"><main>Résumé</main><img src="dot.png"><script type="module" src="./app.js"></script>
                <script>
                  window.probes = [];
                  persona.data.query('notes.list', {rows:[1,2]}).then(result => probes.push(result.rows[1]));
                  persona.actions.invoke('save').catch(() => probes.push('denied'));
                  persona.events.subscribe('ui.invalidate', () => probes.push('refresh'));
                  persona.theme.subscribe(theme => { if(theme.dark) probes.push('dark') });
                  fetch('$target').catch(() => probes.push('offline'));
                  new Image().src = '$target';
                  try {localStorage.setItem('secret','x')} catch (_) { probes.push('isolated') }
                  setTimeout(() => location.replace('$target'), 10);
                </script>""", mapOf("data.json" to "data:application/json;base64,$json",
                    "dot.png" to "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="),
                WebBundleResources(mapOf("app.js" to "import info from './data.json'; probes.push(info.value);"),
                    mapOf("main.css" to "main {color:var(--p-ink)}")))
            val status = bundleStatus(payload)
            val light = HtmlThemeTokens(false, "light", mapOf("--p-ink" to "black"))
            lateinit var sandbox: WebBundleSandbox
            lateinit var bridge: WebBundleBridge
            lateinit var guest: WebView
            val stopped = AtomicReference<String?>(null)
            val api = BundleApi(status)
            ActivityScenario.launch(ComponentActivity::class.java).use { activity ->
                activity.onActivity { screen ->
                    val script = screen.resources.openRawResource(R.raw.extension_web_bundle).bufferedReader().use { it.readText() }
                    val doc = WebBundleAssembler(payload).build(status, light, script)
                    sandbox = WebBundleSandbox(screen)
                    screen.setContentView(sandbox)
                    bridge = WebBundleBridge(CoroutineScope(Dispatchers.Main.immediate), api, status, doc.nonce, { false }, { _, _ -> false },
                        AndroidWebBundleBiometrics(screen, "Notes"), { stopped.set("Unexpected refusal") }) { stopped.set("Bridge closed") }
                    sandbox.open(doc, bridge) { stopped.set("Renderer lost") }
                    guest = sandbox.getChildAt(0) as WebView
                    assertTrue(guest.settings.blockNetworkLoads && !guest.settings.allowContentAccess && !guest.settings.allowFileAccess)
                }
                fun evaluate(expression: String): String {
                    val result = AtomicReference("")
                    val latch = CountDownLatch(1)
                    activity.onActivity {
                        assertNull(stopped.get())
                        guest.evaluateJavascript(expression) { value -> result.set(value); latch.countDown() }
                    }
                    assertTrue(stopped.get() ?: "WebView did not evaluate $expression", latch.await(90, TimeUnit.SECONDS))
                    return result.get()
                }
                fun await(expression: String) {
                    val deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(120)
                    while (System.nanoTime() < deadline) {
                        if (evaluate(expression) == "true") return
                        Thread.sleep(250)
                    }
                    fail("$expression: ${evaluate("[typeof persona,window.probes,document.readyState]")}")
                }
                await("window.probes && [2,42,'offline','isolated','denied'].every(item => probes.includes(item))")
                await("document.images[0].naturalWidth === 1 && document.querySelector('main').textContent === 'Résumé'")
                assertEquals("true", evaluate("Object.isFrozen(persona) && Object.isFrozen(persona.actions) && !persona.reply && !persona.open && !persona.rpc && !window.open"))
                activity.onActivity {
                    bridge.updateTheme(HtmlThemeTokens(true, "dark", mapOf("--p-ink" to "white")))
                    bridge.invalidate()
                }
                await("probes.includes('dark') && probes.includes('refresh') && getComputedStyle(document.querySelector('main')).color === 'rgb(255, 255, 255)'")
                observer.soTimeout = 500
                assertThrows(SocketTimeoutException::class.java) { observer.accept().close() }
                activity.onActivity {
                    assertTrue(api.actions.isEmpty())
                    assertEquals(1, api.queries.size)
                    sandbox.release()
                    assertEquals(0, sandbox.childCount)
                }
            }
        }
    }
}
